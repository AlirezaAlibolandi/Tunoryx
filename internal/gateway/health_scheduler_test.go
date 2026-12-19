package gateway

import (
	"container/heap"
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
	"tunoryx/internal/engine/singbox"
	"tunoryx/internal/feed"
)

func TestHealthRefreshPrecedesLongDiscoveryQueue(t *testing.T) {
	p, a, b := failoverPool()
	now := time.Now()
	a.next = now.Add(-time.Second)
	b.next = now.Add(-time.Hour)
	b.ip = netip.Addr{}
	b.verified = time.Time{}
	heap.Init(&p.queue)
	if n := p.popHealthLocked(now, 4); n != a {
		t.Fatal("healthy revalidation starved by discovery backlog")
	}
	if n := p.popHealthLocked(now, 4); n != b {
		t.Fatal("discovery work lost")
	}
}

func TestHealthStatsPartitionAndInconclusive(t *testing.T) {
	p, a, b := failoverPool()
	a.verified = time.Now().Add(-time.Hour)
	b.ip = netip.Addr{}
	b.verified = time.Time{}
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) {
		return nil, singbox.ErrXrayUnavailable
	})
	runCheck(p, b)
	s := p.Stats()
	if s.Expired != 1 || s.Inconclusive != 1 || s.Failed != 0 || s.CompletedChecks != 1 || s.FirstChecksLastMinute != 1 || s.NeverChecked != 0 || s.ActiveConfigs != 2 {
		t.Fatalf("incorrect health state: %+v", s)
	}
	if s.Healthy+s.Failed+s.Pending+s.Expired+s.Inconclusive+s.Disabled+s.CheckingUnready != s.Nodes {
		t.Fatal("state partition mismatch")
	}
	if time.Until(b.next) < 4*time.Minute {
		t.Fatal("missing engine retried too aggressively")
	}
}

func TestHealthProbeTargetDNSIsNotProxyFailure(t *testing.T) {
	p, a, _ := failoverPool()
	p.resolveHost = func(_ context.Context, host string) (string, error) {
		if host == a.node.Host {
			return "8.8.8.8", nil
		}
		return "", errors.New("probe DNS unavailable")
	}
	runCheck(p, a)
	if a.failures != 0 || !a.inconclusive || a.lastCheckReason != "Probe DNS lookup failed" {
		t.Fatal("probe DNS failure poisoned proxy health")
	}
}

func TestDefaultHealthProbeUsesIndependentFallback(t *testing.T) {
	p, a, _ := failoverPool()
	var fallback bool
	p.resolveHost = func(_ context.Context, host string) (string, error) {
		switch host {
		case "api.ipify.org":
			return "", errors.New("primary probe DNS unavailable")
		case "checkip.amazonaws.com":
			fallback = true
		}
		return "8.8.8.8", nil
	}
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) {
		return nil, singbox.ErrXrayUnavailable
	})
	_, reason, inconclusive, _, _ := p.healthProbe(context.Background(), a.node, "https://api.ipify.org")
	if !fallback || !inconclusive || reason != "Xray executable unavailable" {
		t.Fatal("fallback skipped", reason)
	}
}
