package gateway

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"tunoryx/internal/engine/singbox"
	"tunoryx/internal/feed"
)

func routingPipe(t *testing.T, p *Pool) {
	t.Helper()
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) {
		c, peer := net.Pipe()
		t.Cleanup(func() { peer.Close() })
		return c, nil
	})
}
func TestBalancedCanShareSingleExit(t *testing.T) {
	p, a, b := failoverPool()
	b.ip = a.ip
	p.SetRoutingMode(RoutingBalanced)
	routingPipe(t, p)
	var cs []net.Conn
	var releases []func()
	for i := 0; i < 8; i++ {
		c, done, e := p.Connect(context.Background(), "target.test:443")
		if e != nil {
			t.Fatal(e)
		}
		cs = append(cs, c)
		releases = append(releases, done)
	}
	if p.Stats().Connected != 8 || p.Stats().Active != 1 || p.IPs()[0].Active != 8 {
		t.Fatal(p.Stats(), p.IPs())
	}
	p.SetRoutingMode(RoutingUnique)
	if _, _, e := p.Connect(context.Background(), "target.test:443"); e == nil {
		t.Fatal("unique mode reused shared exit")
	}
	for i, c := range cs {
		c.Close()
		releases[i]()
		releases[i]()
	}
	if len(p.busy) != 0 || len(p.ipUses) != 0 || a.inUse || b.inUse {
		t.Fatal("reservation leak")
	}
}
func TestExistingExclusiveConnectionNotSharedAfterModeChange(t *testing.T) {
	p, a, b := failoverPool()
	b.ip = a.ip
	routingPipe(t, p)
	c, done, e := p.Connect(context.Background(), "target.test:443")
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	defer done()
	p.SetRoutingMode(RoutingBalanced)
	if _, _, e = p.Connect(context.Background(), "target.test:443"); e == nil {
		t.Fatal("exclusive connection was shared")
	}
}
func TestStickyReservesSameIPBeforeFirstDialCompletes(t *testing.T) {
	p, a, b := failoverPool()
	p.SetRoutingMode(RoutingSticky)
	a.latency = time.Millisecond
	b.latency = 2 * time.Millisecond
	ctx := context.WithValue(context.Background(), connectionKey{}, connectionMeta{Client: "127.0.0.1:1234"})
	p.mu.Lock()
	defer p.mu.Unlock()
	n, ip := p.selectConnectionLocked(ctx, "", "target.test:443", nil)
	if n != a {
		t.Fatal("wrong initial route")
	}
	b.latency = time.Nanosecond
	other := context.WithValue(context.Background(), connectionKey{}, connectionMeta{Client: "127.0.0.1:4567"})
	next, nextIP := p.selectConnectionLocked(other, "", "target.test:443", nil)
	if next == nil || nextIP != ip {
		t.Fatal("sticky IP changed")
	}
	p.releaseUseLocked(n, ip)
	p.releaseUseLocked(next, nextIP)
}
func TestSharedCapacityAndLeaseIsolation(t *testing.T) {
	p, a, b := failoverPool()
	b.ip = a.ip
	p.SetRoutingMode(RoutingShared)
	routingPipe(t, p)
	var wg sync.WaitGroup
	type result struct {
		c    net.Conn
		done func()
	}
	out := make(chan result, 64)
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, done, e := p.Connect(context.Background(), "target.test:443")
			if e == nil {
				out <- result{c, done}
			}
		}()
	}
	wg.Wait()
	close(out)
	if len(out) != 32 {
		t.Fatal(len(out))
	}
	for r := range out {
		r.c.Close()
		r.done()
	}
	p.leases = map[string]Lease{"a": {ID: "a", IP: a.ip, Expires: time.Now().Add(time.Minute)}}
	p.claims = map[netip.Addr]string{a.ip: "a"}
	if _, _, e := p.Connect(context.Background(), "target.test:443"); e == nil {
		t.Fatal("leased exit shared")
	}
}
func TestSelectionPrefersMeasuredQuality(t *testing.T) {
	p, a, b := failoverPool()
	a.latency = 100 * time.Millisecond
	b.latency = 200 * time.Millisecond
	b.measuredRate = 4 * 1024 * 1024
	b.speedAt = time.Now()
	p.SetRoutingMode(RoutingFastest)
	p.mu.Lock()
	defer p.mu.Unlock()
	n, ip := p.selectConnectionLocked(context.Background(), "", "target.test:443", nil)
	if n != b {
		t.Fatal("measured throughput ignored")
	}
	p.releaseUseLocked(n, ip)
}
func TestCachePressureDoesNotQuarantine(t *testing.T) {
	p, a, b := failoverPool()
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) {
		return nil, singbox.ErrOutboundCapacity
	})
	if _, _, e := p.Connect(context.Background(), "target.test:443"); e == nil || !fresh(a) || !fresh(b) {
		t.Fatal("local resource pressure quarantined exit")
	}
	runCheck(p, a)
	if !fresh(a) || a.failures != 0 {
		t.Fatal("local resource pressure invalidated check")
	}
}
func TestDNSCachePublicOnly(t *testing.T) {
	var calls atomic.Int32
	d := newDNSCache(func(ctx context.Context, h string) (string, error) {
		calls.Add(1)
		if h == "private.test" {
			return "127.0.0.1", nil
		}
		return "8.8.8.8", nil
	})
	for _, h := range []string{"PUBLIC.TEST.", "public.test"} {
		if ip, e := d.lookup(context.Background(), h); e != nil || ip != "8.8.8.8" {
			t.Fatal(ip, e)
		}
	}
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	for _, h := range []string{"127.0.0.1", "::1", "169.254.169.254", "private.test"} {
		if _, e := d.lookup(context.Background(), h); e == nil {
			t.Fatal(h)
		}
	}
	if ip, e := d.lookup(context.Background(), "1.1.1.1"); e != nil || ip != "1.1.1.1" {
		t.Fatal(ip, e)
	}
}
func TestFirstResponseTimeout(t *testing.T) {
	c, peer := net.Pipe()
	defer c.Close()
	defer peer.Close()
	var failed atomic.Bool
	tracked := &trackedConn{Conn: c, onFailure: func() { failed.Store(true) }}
	tracked.attempted.Store(true)
	tracked.firstWrite.Store(time.Now().Add(-time.Second).UnixNano())
	idle := idleConn{Conn: tracked, timeout: time.Second, activity: newIdleActivity(), firstResponse: 20 * time.Millisecond}
	_, e := idle.Read(make([]byte, 1))
	var ne net.Error
	if !errors.As(e, &ne) || !ne.Timeout() || !failed.Load() {
		t.Fatal(e, failed.Load())
	}
}
