package gateway

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"io"
	"math/big"
	"net"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"tunoryx/internal/feed"
)

func recoveryCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"test.example"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func proxyTestConnection(t *testing.T, p *Pool, target string, socks bool) net.Conn {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = (Server{Dial: p.Connect, Auth: func() ProxyAuth { return ProxyAuth{} }}).Serve(ctx, l)
	}()
	c, e := net.Dial("tcp", l.Addr().String())
	if e != nil {
		cancel()
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close(); cancel(); l.Close(); <-done })
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if socks {
		if _, e = c.Write([]byte{5, 1, 0}); e != nil {
			t.Fatal(e)
		}
		var method [2]byte
		if _, e = io.ReadFull(c, method[:]); e != nil || method != [2]byte{5, 0} {
			t.Fatal(method, e)
		}
		host, port, e := net.SplitHostPort(target)
		if e != nil || port != "443" {
			t.Fatal(target, e)
		}
		request := append([]byte{5, 1, 0, 3, byte(len(host))}, []byte(host)...)
		request = append(request, 1, 187)
		if _, e = c.Write(request); e != nil {
			t.Fatal(e)
		}
		var response [10]byte
		if _, e = io.ReadFull(c, response[:]); e != nil || response[1] != 0 {
			t.Fatal(response, e)
		}
	} else {
		if _, e = io.WriteString(c, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n"); e != nil {
			t.Fatal(e)
		}
		res, e := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: "CONNECT"})
		if e != nil || res.StatusCode != 200 {
			t.Fatal(res, e)
		}
	}
	return c
}

func TestIntelligentTLSRecovery(t *testing.T) {
	for _, socks := range []bool{false, true} {
		name := "CONNECT"
		if socks {
			name = "SOCKS5"
		}
		t.Run(name, func(t *testing.T) {
			p, a, b := failoverPool()
			p.SetRoutingMode(RoutingIntelligent)
			cert := recoveryCertificate(t)
			var first, second atomic.Int32
			p.engine = dialFunc(func(_ context.Context, n feed.Node, _, _ string) (net.Conn, error) {
				c, peer := net.Pipe()
				if n.Host == a.node.Host {
					first.Add(1)
					go func() {
						defer peer.Close()
						var h [5]byte
						if _, e := io.ReadFull(peer, h[:]); e == nil {
							io.CopyN(io.Discard, peer, int64(binary.BigEndian.Uint16(h[3:])))
						}
					}()
				} else {
					second.Add(1)
					go func() {
						defer peer.Close()
						server := tls.Server(peer, &tls.Config{Certificates: []tls.Certificate{cert}, MaxVersion: tls.VersionTLS13})
						var data [4]byte
						if _, e := io.ReadFull(server, data[:]); e == nil {
							server.Write(data[:])
						}
					}()
				}
				return c, nil
			})
			c := proxyTestConnection(t, p, "test.example:443", socks)
			client := tls.Client(c, &tls.Config{ServerName: "test.example", InsecureSkipVerify: true, MinVersion: tls.VersionTLS12})
			if e := client.Handshake(); e != nil {
				t.Fatal(e)
			}
			if _, e := client.Write([]byte("data")); e != nil {
				t.Fatal(e)
			}
			var data [4]byte
			if _, e := io.ReadFull(client, data[:]); e != nil || string(data[:]) != "data" {
				t.Fatal(data, e)
			}
			if first.Load() != 1 || second.Load() != 1 {
				t.Fatal(first.Load(), second.Load())
			}
			p.mu.Lock()
			defer p.mu.Unlock()
			r := autoRoute(context.Background(), Policy{Mode: RoutingIntelligent}, "test.example:443", "")
			bad := p.autoDestinations[destinationKey{Node: a.node.Key(), IP: a.ip, Target: r.destination}]
			good := p.autoDestinations[destinationKey{Node: b.node.Key(), IP: b.ip, Target: r.destination}]
			if bad.Failures != 1 || good.Score != 1 || !p.freshLocked(a) {
				t.Fatal(bad, good)
			}
		})
	}
}

func TestIntelligentTLSAlertIsNotReplayed(t *testing.T) {
	p, _, _ := failoverPool()
	p.SetRoutingMode(RoutingIntelligent)
	var calls atomic.Int32
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) {
		calls.Add(1)
		c, peer := net.Pipe()
		go func() {
			defer peer.Close()
			var h [5]byte
			if _, e := io.ReadFull(peer, h[:]); e == nil {
				io.CopyN(io.Discard, peer, int64(binary.BigEndian.Uint16(h[3:])))
				peer.Write([]byte{21, 3, 3, 0, 2, 2, 40})
			}
		}()
		return c, nil
	})
	c := proxyTestConnection(t, p, "chatgpt.com:443", false)
	client := tls.Client(c, &tls.Config{ServerName: "chatgpt.com", InsecureSkipVerify: true})
	if e := client.Handshake(); e == nil {
		t.Fatal("expected TLS alert")
	}
	if calls.Load() != 1 {
		t.Fatal("replayed after server response", calls.Load())
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, pin := range p.autoPins {
		if pin.confirmed {
			t.Fatal("TLS alert confirmed pin")
		}
	}
}

func TestIntelligentDestinationCooldownAndRestore(t *testing.T) {
	p, a, b := failoverPool()
	p.SetRoutingMode(RoutingIntelligent)
	ctx := autoContext("alice")
	r := autoRoute(ctx, Policy{Mode: RoutingIntelligent}, "example.com:443", "")
	p.recordRouteFailure(r, a, a.generation, a.ip, "example.com:443")
	n, ip := p.selectConnectionLocked(ctx, "", "example.com:443", nil)
	if n != b {
		t.Fatal("failed route selected")
	}
	p.releaseUseLocked(n, ip)
	n, ip = p.selectConnectionLocked(ctx, "", "other.example:443", nil)
	if n != a {
		t.Fatal("unrelated destination affected")
	}
	p.releaseUseLocked(n, ip)
	p.checkpointPath = filepath.Join(t.TempDir(), "health.json")
	if e := p.saveHealth(); e != nil {
		t.Fatal(e)
	}
	q, x, _ := failoverPool()
	if e := q.RestoreHealth(p.checkpointPath); e != nil {
		t.Fatal(e)
	}
	key := destinationKey{Node: x.node.Key(), Target: r.destination, IP: x.ip}
	if v := q.autoDestinations[key]; v.Failures != 1 || !time.Now().Before(v.RetryAfter) {
		t.Fatal(v)
	}
}

func TestIntelligentVideoMovesNewConnections(t *testing.T) {
	p, a, b := failoverPool()
	p.SetRoutingMode(RoutingIntelligent)
	ctx := autoContext("alice")
	now := time.Now()
	a.measuredRate = 4 * 1024 * 1024
	a.speedAt = now
	b.measuredRate = 2 * 1024 * 1024
	b.speedAt = now
	for _, target := range []string{"www.youtube.com:443", "scontent.cdninstagram.com:443"} {
		r := autoRoute(ctx, Policy{Mode: RoutingIntelligent}, target, "")
		if r.Behavior != "throughput" {
			t.Fatal(r)
		}
		n, ip := p.selectConnectionLocked(ctx, "", target, nil)
		if n != a {
			t.Fatal("expected initial fast route")
		}
		for range 4 {
			a.recordAutoRate(r.Family, 128*1024, now)
			b.recordAutoRate(r.Family, 4*1024*1024, now)
		}
		next, nextIP := p.selectConnectionLocked(ctx, "", target, nil)
		if next != b {
			t.Fatal("new connection did not adapt")
		}
		if a.uses != 1 || !a.inUse {
			t.Fatal("existing connection interrupted")
		}
		p.releaseUseLocked(next, nextIP)
		p.releaseUseLocked(n, ip)
	}
}

func TestIntelligentInitialHelloEarlyDataPreserved(t *testing.T) {
	body := []byte{3, 3}
	body = append(body, make([]byte, 32)...)
	body = append(body, 0, 0, 2, 0x13, 1, 1, 0, 0, 4, 0, 42, 0, 0)
	handshake := append([]byte{1, 0, 0, byte(len(body))}, body...)
	record := append([]byte{22, 3, 1, 0, byte(len(handshake))}, handshake...)
	c, peer := net.Pipe()
	defer c.Close()
	defer peer.Close()
	go peer.Write(record)
	r := bufio.NewReaderSize(c, 16389)
	if hello := initialClientHello(c, r); hello != nil {
		t.Fatal("early-data hello eligible for replay")
	}
	got := make([]byte, len(record))
	if _, e := io.ReadFull(r, got); e != nil || string(got) != string(record) {
		t.Fatal(e)
	}
}

func TestIntelligentPassiveMediaRateFromTunnel(t *testing.T) {
	p, a, b := failoverPool()
	p.SetRoutingMode(RoutingIntelligent)
	now := time.Now()
	a.measuredRate = 8 * 1024 * 1024
	a.speedAt = now
	b.measuredRate = 2 * 1024 * 1024
	b.speedAt = now
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) {
		c, peer := net.Pipe()
		go func() {
			defer peer.Close()
			var req [1]byte
			if _, e := io.ReadFull(peer, req[:]); e != nil {
				return
			}
			for range 8 {
				time.Sleep(40 * time.Millisecond)
				if _, e := peer.Write(make([]byte, 16*1024)); e != nil {
					return
				}
			}
		}()
		return c, nil
	})
	c, done, e := p.Connect(autoContext("alice"), "scontent.cdninstagram.com:443")
	if e != nil {
		t.Fatal(e)
	}
	defer done()
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, e = c.Write([]byte("x")); e != nil {
		t.Fatal(e)
	}
	if _, e = io.CopyN(io.Discard, c, 128*1024); e != nil {
		t.Fatal(e)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if v := a.autoRates["instagram"]; v.Samples == 0 || v.Rate < 1 || v.Rate > 1024*1024 {
		t.Fatal(v)
	}
}

func TestIntelligentOpaqueTunnelNoReplay(t *testing.T) {
	p, a, b := failoverPool()
	p.SetRoutingMode(RoutingIntelligent)
	var calls atomic.Int32
	payload := []byte("POST /submit HTTP/1.1\r\n\r\n")
	p.engine = dialFunc(func(_ context.Context, n feed.Node, _, _ string) (net.Conn, error) {
		calls.Add(1)
		c, peer := net.Pipe()
		go func() {
			defer peer.Close()
			if n.Host == a.node.Host {
				io.CopyN(io.Discard, peer, int64(len(payload)))
			} else {
				io.Copy(peer, peer)
			}
		}()
		return c, nil
	})
	c := proxyTestConnection(t, p, "test.example:443", false)
	if _, e := c.Write(payload); e != nil {
		t.Fatal(e)
	}
	var buf [1]byte
	if _, e := c.Read(buf[:]); e == nil {
		t.Fatal("expected first tunnel to close")
	}
	if calls.Load() != 1 {
		t.Fatal("opaque payload was replayed")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	n, ip := p.selectConnectionLocked(context.Background(), "", "test.example:443", nil)
	if n != b {
		t.Fatal("next connection did not prefer alternative")
	}
	p.releaseUseLocked(n, ip)
}

func TestIntelligentTLSRecoveryAttemptLimit(t *testing.T) {
	p, _, _ := failoverPool()
	p.SetRoutingMode(RoutingIntelligent)
	h := DefaultHealth()
	h.Attempts = 1
	p.health = h
	var calls atomic.Int32
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) {
		calls.Add(1)
		c, peer := net.Pipe()
		go func() {
			defer peer.Close()
			var h [5]byte
			if _, e := io.ReadFull(peer, h[:]); e == nil {
				io.CopyN(io.Discard, peer, int64(binary.BigEndian.Uint16(h[3:])))
			}
		}()
		return c, nil
	})
	c := proxyTestConnection(t, p, "test.example:443", false)
	client := tls.Client(c, &tls.Config{ServerName: "test.example", InsecureSkipVerify: true})
	if e := client.Handshake(); e == nil {
		t.Fatal("expected bounded failure")
	}
	if calls.Load() != 1 {
		t.Fatal("attempt limit exceeded", calls.Load())
	}
}
