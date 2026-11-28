package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestCustomProfileIsolationAndSourceFilter(t *testing.T) {
	p, a, b := failoverPool()
	routingPipe(t, p)
	v := DefaultPolicy()
	v.Mode = RoutingUnique
	v.SourceFilters = []SourceFilter{{IDs: map[string]bool{a.node.Key(): true}}}
	c, done, e := p.Connect(WithPolicy(context.Background(), v), "target.test:443")
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	defer done()
	shared := DefaultPolicy()
	shared.Mode = RoutingShared
	shared.AllowedIDs = map[string]bool{a.node.Key(): true}
	if _, _, e = p.Connect(WithPolicy(context.Background(), shared), "target.test:443"); e == nil {
		t.Fatal("shared route bypassed exclusive IP")
	}
	shared.AllowedIDs = map[string]bool{b.node.Key(): true}
	other, release, e := p.Connect(WithPolicy(context.Background(), shared), "target.test:443")
	if e != nil {
		t.Fatal(e)
	}
	other.Close()
	release()
}
func TestCustomReuseCooldown(t *testing.T) {
	p, a, _ := failoverPool()
	routingPipe(t, p)
	v := DefaultPolicy()
	v.Mode = RoutingUnique
	v.ReuseSeconds = 120
	v.AllowIPs = []string{a.ip.String()}
	ctx := WithPolicy(context.Background(), v)
	c, release, e := p.Connect(ctx, "target.test:443")
	if e != nil {
		t.Fatal(e)
	}
	c.Close()
	release()
	if _, _, e = p.Connect(ctx, "target.test:443"); e == nil {
		t.Fatal("reuse cooldown ignored")
	}
}
func TestResourcePauseAndPassiveThreshold(t *testing.T) {
	p, a, _ := failoverPool()
	h := DefaultHealth()
	h.PassiveThreshold = 2
	r := DefaultResources(4)
	r.Paused = true
	p.Configure(h, r)
	if p.Stats().Workers != 0 {
		t.Fatal("pause ignored")
	}
	p.markSuspectForTarget(a, a.generation, "target1:443")
	if !fresh(a) {
		t.Fatal("quarantined before threshold")
	}
	p.markSuspectForTarget(a, a.generation, "target2:443")
	if fresh(a) {
		t.Fatal("threshold did not quarantine")
	}
}
func TestCustomLeaseTTLAndRequestedIP(t *testing.T) {
	p, _, b := failoverPool()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/leases", p.LeaseAPI)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/leases", strings.NewReader(`{"IP":"`+b.ip.String()+`","TTLSeconds":180}`)))
	if w.Code != 200 || len(p.leases) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, v := range p.leases {
		if v.IP != b.ip || time.Until(v.Expires) < 170*time.Second {
			t.Fatal(v)
		}
	}
	if p.claims[netip.MustParseAddr(b.ip.String())] == "" {
		t.Fatal("not reserved")
	}
}
func TestParallelDiagnosticKeepsUniqueExits(t *testing.T) {
	p, _, _ := failoverPool()
	routingPipe(t, p)
	v := DefaultPolicy()
	v.Mode = RoutingUnique
	rows := p.DiagnosticBatch(context.Background(), "target.test:443", v, 4)
	ips := map[string]bool{}
	ok := 0
	for _, r := range rows {
		if r.Error == "" {
			ok++
			if ips[r.IP] {
				t.Fatal("duplicate exit")
			}
			ips[r.IP] = true
		}
	}
	if ok != 2 || p.Stats().Connected != 0 {
		t.Fatal(rows, p.Stats())
	}
}
