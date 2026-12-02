package gateway

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Dial func(context.Context, string) (net.Conn, func(), error)
type Server struct {
	ClientPage         func(string, string, *http.Request) []byte
	Wrap               func(context.Context, net.Conn, string) net.Conn
	Dial               Dial
	Token              string
	Auth               func() ProxyAuth
	Dynamic            func() Server
	PrivateClientsOnly bool
	Protocol           string
	MaxConnections     int
	Prepare            func(context.Context, string, string) (context.Context, func(), error)
}

func (s Server) Serve(ctx context.Context, l net.Listener) error {
	limit := s.MaxConnections
	if limit <= 0 {
		limit = 1024
	}
	slots := make(chan struct{}, limit)
	var wg sync.WaitGroup
	defer wg.Wait()
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	for {
		c, e := l.Accept()
		if e != nil {
			return e
		}
		select {
		case slots <- struct{}{}:
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-slots }()
				defer c.Close()
				stop := context.AfterFunc(ctx, func() { c.Close() })
				defer stop()
				handler := s
				if s.Dynamic != nil {
					handler = s.Dynamic()
				}
				if handler.Dial != nil {
					handler.handle(ctx, c)
				}
			}()
		default:
			c.Close()
		}
	}
}
func relay(client, up net.Conn, r io.Reader) {
	defer up.Close()
	done := make(chan struct{})
	go func() {
		io.Copy(up, r)
		if c, ok := up.(interface{ CloseWrite() error }); ok {
			c.CloseWrite()
		}
		close(done)
	}()
	io.Copy(client, up)
	client.Close()
	up.Close()
	<-done
}
func allowedProxyPeer(remote net.Addr, privateOnly, authenticated bool) bool {
	if !privateOnly && authenticated {
		return true
	}
	addr, ok := remote.(*net.TCPAddr)
	return ok && (addr.IP.IsLoopback() || addr.IP.IsPrivate())
}
func (s Server) handle(ctx context.Context, c net.Conn) {
	c.SetDeadline(time.Now().Add(10 * time.Second))
	lr := &io.LimitedReader{R: c, N: 32768}
	r := bufio.NewReaderSize(lr, 16*1024+5)
	head, e := r.Peek(1)
	if e != nil {
		return
	}
	isSocks := head[0] == 5
	if (s.Protocol == "http" && isSocks) || (s.Protocol == "socks5" && !isSocks) {
		return
	}
	policy := s.authPolicy()
	if !allowedProxyPeer(c.RemoteAddr(), s.PrivateClientsOnly, policy.Enabled) {
		return
	}

	var user string
	var target string
	var req *http.Request
	if isSocks {
		target, e = s.socks(r, c, &user, policy)
		if e != nil {
			return
		}
	} else {
		req, e = http.ReadRequest(r)
		if e != nil {
			return
		}

		if policy.Enabled {
			scheme, cred, _ := strings.Cut(req.Header.Get("Proxy-Authorization"), " ")
			raw, decodeErr := base64.StdEncoding.DecodeString(cred)
			var pw string
			var ok bool
			user, pw, ok = strings.Cut(string(raw), ":")
			if !strings.EqualFold(scheme, "basic") || decodeErr != nil || !ok || !policy.valid(user, pw) {
				io.WriteString(c, "HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm=\"Tunoryx\"\r\nContent-Length: 0\r\n\r\n")
				return
			}
		}
		if req.Method == "CONNECT" {
			target = req.Host
		} else {
			if req.URL.Scheme != "http" || req.URL.Host == "" {
				return
			}
			port := req.URL.Port()
			if port == "" {
				port = "80"
			}
			target = net.JoinHostPort(req.URL.Hostname(), port)
		}
	}
	if s.ClientPage != nil && strings.EqualFold(target, "my.tunoryx.invalid:80") {
		if isSocks || req.Method == "CONNECT" {
			if isSocks {
				c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
			} else {
				io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
			}
			req, e = http.ReadRequest(r)
			if e != nil {
				return
			}
		}
		if (!strings.EqualFold(req.Host, "my.tunoryx.invalid") && !strings.EqualFold(req.Host, "my.tunoryx.invalid:80")) || (req.Method != http.MethodGet && req.Method != http.MethodPost) || req.URL.Path != "/" {
			io.WriteString(c, "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return
		}
		if req.Method == http.MethodPost {
			origin := req.Header.Get("Origin")
			if (origin != "http://my.tunoryx.invalid" && origin != "http://my.tunoryx.invalid:80") || req.ContentLength < 0 || req.ContentLength > 1024 {
				io.WriteString(c, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
				return
			}
		}
		body := s.ClientPage(c.RemoteAddr().String(), user, req.WithContext(context.WithValue(ctx, http.LocalAddrContextKey, c.LocalAddr())))
		fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nCache-Control: no-store\r\nContent-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'\r\nX-Content-Type-Options: nosniff\r\nConnection: close\r\nContent-Length: %d\r\n\r\n", len(body))
		c.Write(body)
		return
	}
	if id := policy.leaseID(user); id != "" {
		ctx = context.WithValue(ctx, leaseKey{}, id)
	}
	kind := "HTTP"
	if isSocks {
		kind = "SOCKS5"
	} else if req.Method == "CONNECT" {
		kind = "CONNECT"
	}
	ctx = context.WithValue(ctx, connectionKey{}, connectionMeta{Client: c.RemoteAddr().String(), Kind: kind})
	if s.Prepare != nil {
		var done func()
		ctx, done, e = s.Prepare(ctx, user, target)
		if e != nil {
			if isSocks {
				c.Write([]byte{5, 2, 0, 1, 0, 0, 0, 0, 0, 0})
			} else {
				io.WriteString(c, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n")
			}
			return
		}
		defer done()
	}
	clientConn := c
	stopClient := context.AfterFunc(ctx, func() { clientConn.Close() })
	defer stopClient()
	idle := time.Duration(policyFrom(ctx, RoutingBalanced).IdleSeconds) * time.Second
	deadline := time.Now().Add(25 * time.Second)
	c.SetDeadline(deadline.Add(3 * time.Second))
	ctx = context.WithValue(ctx, autoAttemptsKey{}, &autoAttempts{tried: make(map[*entry]bool)})
	dialCtx, cancel := context.WithDeadline(ctx, deadline)
	raw, release, e := s.Dial(dialCtx, target)
	cancel()
	if e != nil {
		if isSocks {
			c.Write([]byte{5, 1, 0, 1, 0, 0, 0, 0, 0, 0})
		} else {
			io.WriteString(c, "HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\n\r\n")
		}
		return
	}
	lr.N = 1 << 60
	c.SetDeadline(time.Time{})
	activity := newIdleActivity()
	attempt := s.wrapAttempt(ctx, raw, release, user, idle, activity)
	defer func() { attempt.close() }()
	up := attempt.conn

	c.SetWriteDeadline(time.Now().Add(idle))
	if isSocks {
		if _, e = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); e != nil {
			return
		}
	} else if req.Method == "CONNECT" {
		if _, e = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n"); e != nil {
			return
		}
	} else {
		c = idleConn{Conn: c, timeout: idle, activity: activity}
		lr.R = c
		for _, v := range strings.Split(req.Header.Get("Connection"), ",") {
			req.Header.Del(strings.TrimSpace(v))
		}
		for _, k := range []string{"Proxy-Authorization", "Proxy-Connection", "Upgrade", "Connection", "Keep-Alive"} {
			req.Header.Del(k)
		}
		req.Close = true
		if req.Write(up) == nil {
			resp, e := http.ReadResponse(bufio.NewReader(up), req)
			if e == nil {
				defer resp.Body.Close()
				resp.Close = true
				resp.Write(c)
				return
			}
		}
		io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
		return
	}
	if isSocks || req.Method == "CONNECT" {
		if tracked, ok := attempt.raw.(*trackedConn); ok && tracked.autoRoute.Family != "" && isTLSPort(target) {
			var reply []byte
			attempt, reply, e = s.recoverInitialTLS(ctx, c, r, attempt, user, target, idle, activity, deadline)
			up = attempt.conn
			if len(reply) > 0 {
				c.SetWriteDeadline(time.Now().Add(idle))
				if _, writeErr := c.Write(reply); writeErr != nil {
					return
				}
				c.SetWriteDeadline(time.Time{})
			}
			if e != nil {
				return
			}
		}
	}
	c = idleConn{Conn: c, timeout: idle, activity: activity}
	lr.R = c
	relay(c, up, r)
}
func read(r io.Reader, n int) ([]byte, error) {
	b := make([]byte, n)
	_, e := io.ReadFull(r, b)
	return b, e
}
func field(r *bufio.Reader) (string, error) {
	n, e := r.ReadByte()
	if e != nil {
		return "", e
	}
	b, e := read(r, int(n))
	return string(b), e
}
func (s Server) socks(r *bufio.Reader, c net.Conn, user *string, policy ProxyAuth) (string, error) {
	bad := errors.New("invalid SOCKS request")
	h, e := read(r, 2)
	if e != nil {
		return "", e
	}
	methods, e := read(r, int(h[1]))
	if e != nil {
		return "", e
	}
	method := byte(0)
	if policy.Enabled {
		method = 2
	}
	if h[0] != 5 || !strings.ContainsRune(string(methods), rune(method)) {
		c.Write([]byte{5, 255})
		return "", bad
	}
	if _, e = c.Write([]byte{5, method}); e != nil {
		return "", e
	}
	if policy.Enabled {
		v, e := r.ReadByte()
		if e != nil || v != 1 {
			return "", bad
		}
		u, e := field(r)
		if e != nil {
			return "", e
		}
		pw, e := field(r)
		if e != nil || !policy.valid(u, pw) {
			c.Write([]byte{1, 1})
			return "", bad
		}
		*user = u
		c.Write([]byte{1, 0})
	}
	h, e = read(r, 4)
	if e != nil || h[0] != 5 || h[1] != 1 || h[2] != 0 {
		return "", bad
	}
	var host string
	switch h[3] {
	case 1, 4:
		n := 4
		if h[3] == 4 {
			n = 16
		}
		b, e := read(r, n)
		if e != nil {
			return "", e
		}
		host = net.IP(b).String()
	case 3:
		host, e = field(r)
		if e != nil {
			return "", e
		}
	default:
		return "", bad
	}
	p, e := read(r, 2)
	if e != nil {
		return "", e
	}
	port := binary.BigEndian.Uint16(p)
	if port == 0 {
		return "", fmt.Errorf("invalid port")
	}
	return net.JoinHostPort(host, strconv.Itoa(int(port))), nil
}
