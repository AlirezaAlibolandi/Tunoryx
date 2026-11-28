package gateway

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProxyAuthenticationLive(t *testing.T) {
	var current atomic.Pointer[ProxyAuth]
	current.Store(&ProxyAuth{Enabled: true, Username: "custom", Password: "secret"})
	var calls atomic.Int32
	leases := make(chan string, 32)
	g := Server{Auth: func() ProxyAuth { return *current.Load() }, Dial: func(ctx context.Context, dest string) (net.Conn, func(), error) {
		calls.Add(1)
		id, _ := ctx.Value(leaseKey{}).(string)
		leases <- id
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			b.SetDeadline(time.Now().Add(2 * time.Second))
			b.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 4\r\n\r\npong"))
		}()
		return a, func() {}, nil
	}}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- g.Serve(ctx, l) }()
	defer func() { cancel(); l.Close(); <-done }()
	connect := func() net.Conn {
		c, err := net.DialTimeout("tcp", l.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(2 * time.Second))
		return c
	}
	httpConnect := func(user, pw string, want int) {
		c := connect()
		defer c.Close()
		header := ""
		if user != "" {
			header = "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pw)) + "\r\n"
		}
		fmt.Fprintf(c, "CONNECT example.org:443 HTTP/1.1\r\nHost: example.org:443\r\n%s\r\n", header)
		line, err := bufio.NewReader(c).ReadString('\n')
		if err != nil || !strings.Contains(line, fmt.Sprintf(" %d ", want)) {
			t.Fatalf("want %d: %s %v", want, line, err)
		}
	}
	socksConnect := func(method, want byte, user, pw string, authOK bool) {
		c := connect()
		defer c.Close()
		c.Write([]byte{5, 1, method})
		b, err := read(c, 2)
		if err != nil || b[0] != 5 || b[1] != want {
			t.Fatalf("method %v %v", b, err)
		}
		if want == 255 {
			return
		}
		if want == 2 {
			packet := append([]byte{1, byte(len(user))}, []byte(user)...)
			packet = append(packet, byte(len(pw)))
			packet = append(packet, []byte(pw)...)
			c.Write(packet)
			b, err = read(c, 2)
			if err != nil || (b[1] == 0) != authOK {
				t.Fatalf("auth %v %v", b, err)
			}
			if !authOK {
				return
			}
		}
		c.Write([]byte("\x05\x01\x00\x03\x0bexample.org\x00\x50"))
		b, err = read(c, 10)
		if err != nil || b[1] != 0 {
			t.Fatalf("connect %v %v", b, err)
		}
	}
	httpConnect("", "", 407)
	httpConnect("tunoryx", "secret", 407)
	socksConnect(0, 255, "", "", false)
	socksConnect(2, 2, "custom", "wrong", false)
	if calls.Load() != 0 {
		t.Fatal("unauthorized dial")
	}
	id := strings.Repeat("a", 32)
	httpConnect("custom+"+id, "secret", 200)
	if got := <-leases; got != id {
		t.Fatal("lease not propagated", got)
	}
	socksConnect(2, 2, "custom", "secret", true)
	<-leases
	current.Store(&ProxyAuth{Enabled: false, Username: "custom", Password: "secret"})
	httpConnect("", "", 200)
	<-leases
	httpConnect("custom+"+id, "secret", 200)
	if got := <-leases; got != "" {
		t.Fatal("unauthenticated lease selected", got)
	}
	socksConnect(0, 0, "", "", true)
	<-leases
	socksConnect(2, 255, "custom", "secret", false)
	current.Store(&ProxyAuth{Enabled: true, Username: "new", Password: "changed"})
	httpConnect("custom", "secret", 407)
	httpConnect("new", "changed", 200)
	<-leases
	socksConnect(0, 255, "", "", false)
	socksConnect(2, 2, "new", "changed", true)
	<-leases
}

func TestUnauthenticatedForwardStripsCredentials(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer l.Close()
	seen := make(chan string, 1)
	g := Server{Auth: func() ProxyAuth { return ProxyAuth{} }, Dial: func(context.Context, string) (net.Conn, func(), error) {
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			b.SetDeadline(time.Now().Add(time.Second))
			r, e := http.ReadRequest(bufio.NewReader(b))
			if e != nil {
				seen <- e.Error()
				return
			}
			seen <- r.Header.Get("Proxy-Authorization")
			io.WriteString(b, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
		}()
		return a, func() {}, nil
	}}
	done := make(chan error, 1)
	go func() { done <- g.Serve(ctx, l) }()
	defer func() { cancel(); l.Close(); <-done }()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	fmt.Fprint(c, "GET http://example.org/ HTTP/1.1\r\nHost: example.org\r\nProxy-Authorization: Basic abc\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || <-seen != "" {
		t.Fatal("forward failed or credentials leaked")
	}
}

func TestProxyLANAdmission(t *testing.T) {
	for _, tc := range []struct {
		ip                      string
		privateOnly, auth, want bool
	}{
		{"192.168.1.5", false, false, true}, {"172.16.10.2", true, false, true}, {"10.0.0.4", false, true, true}, {"fd00::2", false, false, true}, {"::1", false, false, true}, {"8.8.8.8", false, false, false}, {"8.8.8.8", true, true, false}, {"8.8.8.8", false, true, true},
	} {
		if got := allowedProxyPeer(&net.TCPAddr{IP: net.ParseIP(tc.ip)}, tc.privateOnly, tc.auth); got != tc.want {
			t.Fatalf("%+v: %v", tc, got)
		}
	}
}

func TestPrivateInterfaceProxyWithoutCredentials(t *testing.T) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var host string
	for _, a := range addrs {
		ip, _, e := net.ParseCIDR(a.String())
		if e == nil && ip.To4() != nil && ip.IsPrivate() {
			host = ip.String()
			break
		}
	}
	if host == "" {
		t.Skip("no private IPv4 interface")
	}
	l, err := net.Listen("tcp4", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var calls atomic.Int32
	g := Server{Auth: func() ProxyAuth { return ProxyAuth{} }, Dial: func(context.Context, string) (net.Conn, func(), error) {
		calls.Add(1)
		a, b := net.Pipe()
		return a, func() { b.Close() }, nil
	}}
	go func() { done <- g.Serve(ctx, l) }()
	defer func() { cancel(); l.Close(); <-done }()
	connect := func() net.Conn {
		c, e := net.DialTimeout("tcp4", l.Addr().String(), time.Second)
		if e != nil {
			t.Fatal(e)
		}
		c.SetDeadline(time.Now().Add(2 * time.Second))
		return c
	}
	c := connect()
	fmt.Fprint(c, "CONNECT example.org:443 HTTP/1.1\r\nHost: example.org:443\r\n\r\n")
	line, e := bufio.NewReader(c).ReadString('\n')
	c.Close()
	if e != nil || !strings.Contains(line, " 200 ") {
		t.Fatal(line, e)
	}
	c = connect()
	c.Write([]byte{5, 1, 0})
	b, e := read(c, 2)
	if e != nil || b[1] != 0 {
		c.Close()
		t.Fatal(b, e)
	}
	c.Write([]byte("\x05\x01\x00\x03\x0bexample.org\x00\x50"))
	b, e = read(c, 10)
	c.Close()
	if e != nil || b[1] != 0 || calls.Load() != 2 {
		t.Fatal(b, e, calls.Load())
	}
}
