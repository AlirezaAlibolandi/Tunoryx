package gateway

import (
	"context"
	"io"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestTrafficLedgerPeriodsPersistenceAndBudget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traffic.json")
	l, e := OpenTrafficLedger(path)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	l.add(now.AddDate(0, 0, -1), "client_proxy", 100, 20)
	l.add(now, "health_check", 1048576, 10)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); l.add(now, "client_proxy", 10, 5) }()
	}
	wg.Wait()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c := &accountedConn{a, l, "client_direct"}
	go func() { _, _ = b.Write([]byte("abc")); _, _ = io.ReadFull(b, make([]byte, 4)) }()
	if _, e = io.ReadFull(c, make([]byte, 3)); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Write([]byte("abcd")); e != nil {
		t.Fatal(e)
	}
	r, e := l.report(now, "today", "", "", 1)
	if e != nil || r.Categories["client_proxy"].total() != 300 || r.Categories["client_direct"].total() != 7 || r.TodayTests != 1048586 || !l.budgetReached(1) || l.budgetReached(2) {
		t.Fatal(r, e)
	}
	if e = l.Flush(); e != nil {
		t.Fatal(e)
	}
	l, e = OpenTrafficLedger(path)
	if e != nil {
		t.Fatal(e)
	}
	r, e = l.report(now, "7d", "", "", 1)
	if e != nil || r.Categories["client_proxy"].total() != 420 || len(r.Buckets) != 7 {
		t.Fatal(r, e)
	}
	r, e = l.report(now, "all", "", "", 0)
	if e != nil || r.Categories["client_direct"].total() != 7 {
		t.Fatal(r, e)
	}
	if _, e = l.report(now, "custom", "2020-01-01", "2040-01-01", 0); e == nil {
		t.Fatal("invalid range accepted")
	}
	p, _, _ := failoverPool()
	p.SetTrafficLedger(l)
	res := DefaultResources(4)
	res.DailyTestMiB = 1
	p.Configure(DefaultHealth(), res)
	if p.capacity() != 0 {
		t.Fatal("budget not enforced")
	}
}

func TestSourceAvailabilityDrainsAndRechecks(t *testing.T) {
	p, a, b := failoverPool()
	id := a.node.Key()
	old := a.generation
	p.SetSourceDisabled(map[string]bool{id: true})
	if p.freshLocked(a) || p.Retest(id) || a.queueIndex != 0 || a.generation <= old || !p.freshLocked(b) || p.Progress([]string{id}).Disabled != 1 {
		t.Fatal("source disable failed")
	}
	n, ip := p.reserve()
	if n != b {
		t.Fatal("disabled exit selected")
	}
	delete(p.busy, ip)
	p.SetSourceDisabled(nil)
	if a.sourceDisabled || !a.suspect || a.queueIndex == 0 || p.freshLocked(a) {
		t.Fatal("revalidation not scheduled")
	}
}

func TestDirectRoutingAccountingAndPublicGuard(t *testing.T) {
	p, _, _ := failoverPool()
	l, e := OpenTrafficLedger(filepath.Join(t.TempDir(), "traffic.json"))
	if e != nil {
		t.Fatal(e)
	}
	p.SetTrafficLedger(l)
	a, b := net.Pipe()
	defer b.Close()
	calls := 0
	dial := func(_ context.Context, network, dest string) (net.Conn, error) {
		calls++
		if network != "tcp" || dest != "8.8.8.8:443" {
			t.Fatal(network, dest)
		}
		return a, nil
	}
	if _, _, e = p.connectDirectDial(context.Background(), "127.0.0.1:443", "localhost:443", dial); e == nil || calls != 0 {
		t.Fatal("private target allowed")
	}
	c, done, e := p.connectDirectDial(context.Background(), "8.8.8.8:443", "example.com:443", dial)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	defer done()
	go func() { _, _ = b.Write([]byte("abc")) }()
	if _, e = io.ReadFull(c, make([]byte, 3)); e != nil {
		t.Fatal(e)
	}
	if p.Stats().Connected != 1 {
		t.Fatal("direct not tracked")
	}
	done()
	done()
	if p.Stats().Connected != 0 || p.Stats().Downloaded != 3 {
		t.Fatal(p.Stats())
	}
	r, e := p.TrafficReport("today", "", "")
	if e != nil || r.Categories["client_direct"].Downloaded != 3 || r.Categories["client_proxy"].total() != 0 {
		t.Fatal(r, e)
	}
	ctx := WithPolicy(context.WithValue(context.Background(), leaseKey{}, "reserved"), Policy{Direct: true})
	if _, _, e = p.Connect(ctx, "example.com:443"); e == nil {
		t.Fatal("direct bypassed reserved exit")
	}
}
