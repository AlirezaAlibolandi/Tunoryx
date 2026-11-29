package gateway

import (
	"bufio"
	"container/heap"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"testing"
	"time"
	"tunoryx/internal/feed"
)

type dialFunc func(context.Context, feed.Node, string, string) (net.Conn, error)

func (f dialFunc) Dial(ctx context.Context, n feed.Node, server, dest string) (net.Conn, error) {
	return f(ctx, n, server, dest)
}

func failoverPool() (*Pool, *entry, *entry) {
	a := &entry{node: feed.Node{Type: "http", Host: "a.test", Port: 80}, ip: netip.MustParseAddr("8.8.8.8"), verified: time.Now(), latency: time.Millisecond, next: time.Now().Add(time.Minute)}
	b := &entry{node: feed.Node{Type: "http", Host: "b.test", Port: 80}, ip: netip.MustParseAddr("1.1.1.1"), verified: time.Now(), latency: 2 * time.Millisecond, next: time.Now().Add(time.Minute)}
	p := &Pool{nodes: map[string]*entry{a.node.Key(): a, b.node.Key(): b}, busy: map[netip.Addr]bool{}, limit: 2, maximum: 4, probe: "http://probe.test/ip", resolveHost: func(context.Context, string) (string, error) { return "8.8.4.4", nil }}
	heap.Push(&p.queue, a)
	heap.Push(&p.queue, b)
	return p, a, b
}

func TestConnectQuarantinesAndFailsOver(t *testing.T) {
	p, a, b := failoverPool()
	var calls []string
	p.engine = dialFunc(func(_ context.Context, n feed.Node, _, _ string) (net.Conn, error) {
		calls = append(calls, n.Host)
		if n == a.node {
			return nil, errors.New("upstream unavailable")
		}
		c, peer := net.Pipe()
		t.Cleanup(func() { peer.Close() })
		return c, nil
	})
	c, done, err := p.Connect(context.Background(), "target.test:443")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	defer done()
	if fmt.Sprint(calls) != "[a.test b.test]" || fresh(a) || !a.suspect || a.ip.IsValid() || len(p.busy) != 1 || !p.busy[b.ip] || p.queue[0] != a {
		t.Fatal(calls, p.Stats())
	}
	if p.Stats().Healthy != 1 || p.Stats().Available != 0 {
		t.Fatal(p.Stats())
	}
	if _, _, err = p.Connect(context.Background(), "target.test:443"); err == nil {
		t.Fatal("failed or busy exit reused")
	}
	done()
	done()
	if len(p.busy) != 0 || b.inUse {
		t.Fatal("reservation leaked")
	}
}

func TestConnectDoesNotCrossLease(t *testing.T) {
	p, a, b := failoverPool()
	id := "lease"
	ip := a.ip
	p.leases = map[string]Lease{id: {ID: id, IP: ip, Expires: time.Now().Add(time.Minute)}}
	p.claims = map[netip.Addr]string{ip: id}
	calls := 0
	p.engine = dialFunc(func(_ context.Context, n feed.Node, _, _ string) (net.Conn, error) {
		calls++
		if n == b.node {
			t.Fatal("crossed lease")
		}
		return nil, errors.New("failed")
	})
	ctx := context.WithValue(context.Background(), leaseKey{}, id)
	if _, _, err := p.Connect(ctx, "target.test:443"); err == nil || calls != 1 || len(p.busy) != 0 || p.claims[ip] != id {
		t.Fatal(err, calls)
	}
}

func TestDestinationFailureDoesNotQuarantine(t *testing.T) {
	p, a, b := failoverPool()
	p.resolveHost = func(context.Context, string) (string, error) { return "", errors.New("destination denied") }
	if _, _, err := p.Connect(context.Background(), "target.test:443"); err == nil || !fresh(a) || !fresh(b) || len(p.busy) != 0 {
		t.Fatal(err)
	}
}

func TestCanceledDialDoesNotQuarantine(t *testing.T) {
	p, a, b := failoverPool()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) {
		cancel()
		return nil, context.Canceled
	})
	if _, _, err := p.Connect(ctx, "target.test:443"); err == nil || !fresh(a) || !fresh(b) || len(p.busy) != 0 {
		t.Fatal(err)
	}
}

func TestEarlyUpstreamEOFQuarantines(t *testing.T) {
	p, a, _ := failoverPool()
	c, peer := net.Pipe()
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) { return c, nil })
	go func() { defer peer.Close(); io.CopyN(io.Discard, peer, 4) }()
	conn, done, err := p.Connect(context.Background(), "target.test:443")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	defer done()
	conn.SetDeadline(time.Now().Add(time.Second))
	if _, err = conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if fresh(a) || !a.suspect || p.queue[0] != a {
		t.Fatal("early EOF left exit healthy")
	}
}

func TestNormalDisconnectDoesNotQuarantine(t *testing.T) {
	p, a, _ := failoverPool()
	c, peer := net.Pipe()
	defer peer.Close()
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) { return c, nil })
	conn, done, err := p.Connect(context.Background(), "target.test:443")
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	go io.Copy(io.Discard, peer)
	if _, err = conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	conn.Read(make([]byte, 1))
	if !fresh(a) {
		t.Fatal("local close quarantined exit")
	}
}

func probeConn() net.Conn {
	a, b := net.Pipe()
	go func() {
		defer b.Close()
		if _, err := http.ReadRequest(bufio.NewReader(b)); err == nil {
			io.WriteString(b, "HTTP/1.1 200 OK\r\nContent-Length: 7\r\n\r\n8.8.8.8")
		}
	}()
	return a
}
func runCheck(p *Pool, n *entry) {
	p.mu.Lock()
	if n.queueIndex > 0 {
		heap.Remove(&p.queue, n.queueIndex-1)
	}
	n.checking = true
	p.checking++
	p.mu.Unlock()
	p.check(context.Background(), n)
}
func TestSuspectRequiresSuccessfulRecheck(t *testing.T) {
	p, a, _ := failoverPool()
	p.markSuspectForTarget(a, a.generation, "")
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) { return nil, errors.New("offline") })
	runCheck(p, a)
	if fresh(a) || a.failures != 1 || a.suspect || time.Until(a.next) < 50*time.Second || p.limit != 2 {
		t.Fatal("failed probe did not back off")
	}
	p.engine = dialFunc(func(_ context.Context, _ feed.Node, _, target string) (net.Conn, error) {
		if target != "8.8.4.4:80" {
			return nil, errors.New("unexpected probe destination")
		}
		return probeConn(), nil
	})
	runCheck(p, a)
	if !fresh(a) || a.failures != 0 || a.suspect || len(p.queue) != 2 {
		t.Fatal("successful recheck did not restore exit")
	}
}

func TestInFlightProbeCannotRestoreInvalidatedExit(t *testing.T) {
	p, a, _ := failoverPool()
	started := make(chan struct{})
	proceed := make(chan struct{})
	p.engine = dialFunc(func(_ context.Context, _ feed.Node, _, target string) (net.Conn, error) {
		if target != "8.8.4.4:80" {
			return nil, errors.New("unexpected probe destination")
		}
		close(started)
		<-proceed
		return probeConn(), nil
	})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); runCheck(p, a) }()
	<-started
	p.markSuspectForTarget(a, 0, "")
	close(proceed)
	wg.Wait()
	if fresh(a) || !a.suspect || len(p.queue) != 2 || p.queue[0] != a {
		t.Fatal("stale probe restored invalid exit")
	}
}

func TestTargetCooldownSurvivesHealthyProbe(t *testing.T) {
	p, a, b := failoverPool()
	p.markSuspectForTarget(a, 0, "target.test:443")
	p.engine = dialFunc(func(_ context.Context, _ feed.Node, _, target string) (net.Conn, error) {
		if target != "8.8.4.4:80" {
			return nil, errors.New("unexpected probe destination")
		}
		return probeConn(), nil
	})
	runCheck(p, a)
	if !fresh(a) {
		t.Fatal("expected healthy probe")
	}
	p.mu.Lock()
	a.latency = time.Nanosecond
	n, ip := p.selectExceptLocked("", "target.test:443", nil)
	if n != b {
		p.mu.Unlock()
		t.Fatal("failed destination immediately retried")
	}
	delete(p.busy, ip)
	n, ip = p.selectExceptLocked("", "other.test:443", nil)
	delete(p.busy, ip)
	p.mu.Unlock()
	if n != a {
		t.Fatal("healthy proxy blocked for unrelated destination")
	}
}

func TestConcurrentConnectionsNeverReuseExit(t *testing.T) {
	p, a, b := failoverPool()
	b.ip = a.ip
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) {
		c, peer := net.Pipe()
		t.Cleanup(func() { peer.Close() })
		return c, nil
	})
	type result struct {
		c    net.Conn
		done func()
	}
	winners := make(chan result, 64)
	var wg sync.WaitGroup
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, done, err := p.Connect(context.Background(), "target.test:443")
			if err == nil {
				winners <- result{c, done}
			}
		}()
	}
	wg.Wait()
	close(winners)
	if len(winners) != 1 {
		t.Errorf("expected one winner, got %d", len(winners))
	}
	for r := range winners {
		r.c.Close()
		r.done()
	}
	if len(p.busy) != 0 {
		t.Fatal("exit remained reserved")
	}
}
