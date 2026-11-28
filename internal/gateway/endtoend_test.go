package gateway

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"tunoryx/internal/storage"
)

func TestVerifiedTunnel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" {
			http.Error(w, "CONNECT expected", 400)
			return
		}
		c, rw, e := w.(http.Hijacker).Hijack()
		if e != nil {
			return
		}
		defer c.Close()
		fmt.Fprint(rw, "HTTP/1.1 200 OK\r\n\r\n")
		rw.Flush()
		if r.Host == "127.0.0.1:80" {
			req, e := http.ReadRequest(rw.Reader)
			if e != nil || req.URL.Path != "/ip" {
				return
			}
			fmt.Fprint(c, "HTTP/1.1 200 OK\r\nContent-Length: 7\r\n\r\n8.8.8.8")
		} else {
			b := make([]byte, 4)
			if _, e := io.ReadFull(rw, b); e == nil {
				c.Write(b)
			}
		}
	}))
	defer upstream.Close()
	db, e := storage.Open(filepath.Join(t.TempDir(), "db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, e := New(ctx, db, "http://probe.test/ip", 2)
	if e != nil {
		t.Fatal(e)
	}
	p.resolveHost = func(context.Context, string) (string, error) { return "127.0.0.1", nil }
	if a, _, e := p.Import(upstream.URL); a != 1 || e != nil {
		t.Fatal(a, e)
	}
	var n *entry
	for _, node := range p.nodes {
		n = node
	}
	p.checking = 1
	p.check(ctx, n)
	if p.Stats().Unique != 1 {
		t.Fatal(p.Stats())
	}
	c, done, e := p.Connect(ctx, net.JoinHostPort("echo.test", "443"))
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	defer done()
	c.SetDeadline(time.Now().Add(time.Second))
	if _, _, e := p.Connect(ctx, "other.test:443"); e == nil {
		t.Fatal("duplicate exit")
	}
	io.WriteString(c, "ping")
	value, e := bufio.NewReader(c).Peek(4)
	if e != nil || strings.Compare(string(value), "ping") != 0 {
		t.Fatal(string(value), e)
	}
}
