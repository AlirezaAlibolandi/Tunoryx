package gateway

import (
	"context"
	"testing"
	"time"
)

func TestPersonalSmartModesKeepRestrictions(t *testing.T) {
	_, n, _ := failoverPool()
	p := DefaultPolicy()
	p.PersonalRoute = "mode:latency"
	if PersonalRoutingMode(p.PersonalRoute) != RoutingLatency || !p.eligible(n, n.node.Key()) {
		t.Fatal("smart mode filtered healthy candidate")
	}
	p.DenyIPs = []string{n.ip.String()}
	if p.eligible(n, n.node.Key()) {
		t.Fatal("smart mode bypassed IP restriction")
	}
	p.DenyIPs = nil
	p.PersonalRoute = "mode:invalid"
	if PersonalRoutingMode(p.PersonalRoute) != "" || p.eligible(n, n.node.Key()) {
		t.Fatal("unknown mode allowed")
	}
}

func TestPreferredRegionsPriorityAndFallback(t *testing.T) {
	p, a, b := failoverPool()
	a.country = exitCountry{Code: "DE", Checked: time.Now()}
	b.country = exitCountry{Code: "NL", Checked: time.Now()}
	policy := DefaultPolicy()
	policy.PersonalRoute = "regions:NL,DE"
	ctx := WithPolicy(context.Background(), policy)
	n, ip := p.selectConnectionLocked(ctx, "", "target.test:443", nil)
	if n != b {
		t.Fatalf("first priority was not selected: %v", ip)
	}
	p.releaseUseLocked(n, ip)
	n, ip = p.selectConnectionLocked(ctx, "", "target.test:443", map[*entry]bool{b: true})
	if n != a {
		t.Fatalf("fallback was not selected: %v", ip)
	}
	p.releaseUseLocked(n, ip)
	policy.DenyIPs = []string{a.ip.String()}
	ctx = WithPolicy(context.Background(), policy)
	n, _ = p.selectConnectionLocked(ctx, "", "target.test:443", map[*entry]bool{b: true})
	if n != nil {
		t.Fatal("fallback bypassed administrator deny list")
	}
	for _, v := range []string{"regions:DE,DE", "regions:DE", "regions:DE,unknown", "regions:DE,NL,GB,US,FR,CA"} {
		if PreferredRegions(v) != nil {
			t.Fatalf("invalid region list: %s", v)
		}
	}
}
