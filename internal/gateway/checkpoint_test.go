package gateway

import (
	"context"
	"net/netip"
	"path/filepath"
	"testing"
	"time"
)

func TestHealthCheckpointRestoresOnlyEligibleExits(t *testing.T) {
	p, a, b := failoverPool()
	path := filepath.Join(t.TempDir(), "health.json")
	p.checkpointPath = path
	a.verified = time.Now().Add(-time.Hour)
	a.measuredRate = 500000
	a.speedBytes = 65536
	a.speedAt = time.Now()
	b.suspect = true
	b.ip = netip.Addr{}
	if err := p.saveHealth(); err != nil {
		t.Fatal(err)
	}
	q, c, d := failoverPool()
	for _, n := range []*entry{c, d} {
		n.ip = netip.Addr{}
		n.verified = time.Time{}
	}
	if err := q.RestoreHealth(path); err != nil {
		t.Fatal(err)
	}
	if !q.freshLocked(c) || q.freshLocked(d) || c.measuredRate != a.measuredRate || !c.verified.Equal(a.verified) {
		t.Fatalf("bad restore: %+v %+v", c, d)
	}
	if n, _ := q.selectConnectionLocked(context.Background(), "", "", nil); n != nil {
		t.Fatal("exclusive routing accepted cached exit")
	}
	q.SetRoutingMode(RoutingBalanced)
	n, ip := q.selectConnectionLocked(context.Background(), "", "", nil)
	if n != c || ip != a.ip {
		t.Fatal("shared routing did not restore cached exit")
	}
	q.releaseUseLocked(n, ip)
	c.restoredUntil = time.Now().Add(-time.Second)
	if q.freshLocked(c) {
		t.Fatal("expired cached exit accepted")
	}
}

func TestHealthCheckpointRejectsStaleAndChangedProbe(t *testing.T) {
	p, a, b := failoverPool()
	p.checkpointPath = filepath.Join(t.TempDir(), "health.json")
	a.verified = time.Now().Add(-25 * time.Hour)
	b.failures = 3
	b.ip = netip.Addr{}
	b.next = time.Now().Add(time.Minute)
	if err := p.saveHealth(); err != nil {
		t.Fatal(err)
	}
	q, c, d := failoverPool()
	for _, n := range []*entry{c, d} {
		n.ip = netip.Addr{}
		n.verified = time.Time{}
	}
	if err := q.RestoreHealth(p.checkpointPath); err != nil {
		t.Fatal(err)
	}
	if q.freshLocked(c) || q.freshLocked(d) || d.failures != 3 || time.Until(d.next) < 50*time.Second {
		t.Fatal("stale result or backoff restore incorrect")
	}
	q2, c2, _ := failoverPool()
	c2.ip = netip.Addr{}
	q2.probe = "https://other.test/"
	if err := q2.RestoreHealth(p.checkpointPath); err != nil {
		t.Fatal(err)
	}
	if q2.freshLocked(c2) {
		t.Fatal("changed probe reused result")
	}
}
