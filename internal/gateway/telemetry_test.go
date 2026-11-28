package gateway

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"
	"tunoryx/internal/feed"
)

func TestTrackedTraffic(t *testing.T) {
	node := feed.Node{Type: "http", Host: "example.org", Port: 80}
	id := node.Key()
	ip := netip.MustParseAddr("8.8.8.8")
	n := &entry{node: node, ip: ip, verified: time.Now()}
	p := &Pool{nodes: map[string]*entry{id: n}, busy: map[netip.Addr]bool{ip: true}}
	a, b := net.Pipe()
	defer b.Close()
	c, release, e := p.track(context.Background(), n, ip, "example.org:443", a, func() { p.mu.Lock(); delete(p.busy, ip); p.mu.Unlock() })
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	defer release()
	go func() { b.Write([]byte("hello")) }()
	buf := make([]byte, 5)
	if k, e := c.Read(buf); k != 5 || e != nil {
		t.Fatal(k, e)
	}
	p.mu.Lock()
	p.sampleLocked(time.Now())
	p.mu.Unlock()
	rows := p.Connections()
	if len(rows) != 1 || rows[0].Downloaded != 5 || rows[0].IP != ip.String() {
		t.Fatal(rows)
	}
	if !p.Disconnect(rows[0].ID) {
		t.Fatal("disconnect failed")
	}
	release()
	release()
	r, _ := p.Proxy(id)
	if r.Downloaded != 5 || r.Active != 0 || len(p.Connections()) != 0 {
		t.Fatal(r)
	}
	if p.IPs()[0].Status != "available" {
		t.Fatal(p.IPs())
	}
}
