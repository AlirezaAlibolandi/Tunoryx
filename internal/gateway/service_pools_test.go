package gateway

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"testing"
	"time"
	"tunoryx/internal/feed"
)

func configureServiceTest(t *testing.T, p *Pool, nodes ...*entry) {
	t.Helper()
	cfg := DefaultServicePoolSettings()
	cfg.Families = []string{"openai", "youtube"}
	if !p.SetServicePoolSettings(cfg) {
		t.Fatal("invalid defaults")
	}
	ids := map[string]bool{}
	for _, n := range nodes {
		ids[n.node.Key()] = true
	}
	p.SetSubscriptionAvailability(nil, ids)
	p.SetRoutingMode(RoutingIntelligent)
}

func readyService(n *entry, family string, delay int64, now time.Time) {
	if n.serviceResults == nil {
		n.serviceResults = map[string]serviceResult{}
	}
	n.serviceResults[family] = serviceResult{IP: n.ip, Generation: n.generation, CheckedAt: now, Ready: true, LatencyMS: delay}
}

func TestServicePoolRoutingAndIsolation(t *testing.T) {
	p, a, b := failoverPool()
	configureServiceTest(t, p, a, b)
	now := time.Now()
	readyService(a, "openai", 100, now)
	readyService(b, "youtube", 200, now)
	check := func(target string, expected *entry) {
		t.Helper()
		p.mu.Lock()
		defer p.mu.Unlock()
		n, ip := p.selectConnectionLocked(autoContext("alice"), "", target, nil)
		if n != expected {
			t.Fatalf("%s: selected %v, expected %v", target, n, expected)
		}
		if n != nil {
			p.releaseUseLocked(n, ip)
		}
	}
	check("api.openai.com:443", a)
	check("www.youtube.com:443", b)
	check("r1.googlevideo.com:443", b)
	a.serviceResults["openai"] = serviceResult{IP: a.ip, Generation: a.generation, CheckedAt: now.Add(-time.Hour), Ready: true}
	check("chatgpt.com:443", nil)
	cfg := p.ServicePoolSettings()
	cfg.Strict = false
	p.SetServicePoolSettings(cfg)
	check("chatgpt.com:443", a)
	readyService(b, "openai", 400, now)
	check("chatgpt.com:443", b)
	p.SetSubscriptionAvailability(nil, map[string]bool{a.node.Key(): true})
	cfg.Strict = true
	p.SetServicePoolSettings(cfg)
	check("chatgpt.com:443", nil)
}

func TestServicePoolPinAndGeneration(t *testing.T) {
	p, a, b := failoverPool()
	configureServiceTest(t, p, a, b)
	readyService(a, "openai", 500, time.Now())
	readyService(b, "openai", 10, time.Now())
	ctx := autoContext("alice")
	r := autoRoute(ctx, policyFrom(ctx, RoutingIntelligent), "chatgpt.com:443", "")
	p.mu.Lock()
	p.reserveAutoLocked(r, a.ip, a.node.Key())
	p.confirmAutoLocked(r, a.ip, a.node.Key())
	p.releaseAutoLocked(r, a.ip)
	n, ip := p.selectConnectionLocked(ctx, "", "chatgpt.com:443", nil)
	if n != a {
		t.Fatal("benchmark must preserve established pin")
	}
	p.releaseUseLocked(n, ip)
	a.generation++
	n, _ = p.selectConnectionLocked(ctx, "", "chatgpt.com:443", nil)
	p.mu.Unlock()
	if n != nil {
		t.Fatal("stale generation or different pinned IP accepted")
	}
}

func TestServicePoolResponsePolicy(t *testing.T) {
	openai, _ := serviceProbe("openai")
	youtube, _ := serviceProbe("youtube")
	discord, _ := serviceProbe("discord")
	for _, tc := range []struct {
		probe  ServiceProbe
		status int
		body   string
		want   bool
	}{
		{openai, 401, `{"error":{"message":"Missing bearer authentication"}}`, true},
		{openai, 401, `{"error":{"message":"country not supported"}}`, false},
		{openai, 403, `{"error":{"message":"authentication"}}`, false},
		{openai, 429, "rate limited", false},
		{openai, 401, "<html>unauthorized</html>", false},
		{youtube, 204, "", true},
		{youtube, 200, "blocked", false},
		{youtube, 302, "redirect", false},
		{discord, 200, `{"url":"wss://gateway.discord.gg"}`, true},
		{discord, 200, `{"url":"wss://other.example"}`, false},
	} {
		if got := serviceResponseOK(tc.probe, tc.status, []byte(tc.body)); got != tc.want {
			t.Fatalf("%+v: got %v", tc, got)
		}
	}
	for _, probe := range serviceProbes {
		u, err := url.Parse(probe.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" || classifyService(net.JoinHostPort(u.Hostname(), "443")).Family != probe.Family {
			t.Fatalf("unmatched probe: %+v", probe)
		}
	}
	if len(serviceProbes) != len(serviceFamilies)-2 {
		t.Fatalf("missing service family: %d vs %d", len(serviceProbes), len(serviceFamilies)-2)
	}
}

func TestServicePoolSchedulerUsesImportedNode(t *testing.T) {
	p, a, b := failoverPool()
	configureServiceTest(t, p, a)
	readyService(a, "openai", 100, time.Now())
	readyService(b, "youtube", 100, time.Now())
	var used feed.Node
	p.engine = dialFunc(func(ctx context.Context, node feed.Node, server, target string) (net.Conn, error) {
		used = node
		client, peer := net.Pipe()
		go func() {
			defer peer.Close()
			req, err := http.ReadRequest(bufio.NewReader(peer))
			if err != nil {
				return
			}
			req.Body.Close()
			fmt.Fprint(peer, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
		}()
		return client, nil
	})
	p.mu.Lock()
	job, ok := p.nextServiceJobLocked(time.Now())
	p.mu.Unlock()
	if !ok || job.node != a || job.probe.Family != "youtube" {
		t.Fatalf("unexpected job: %+v", job)
	}
	job.probe.URL = "http://www.youtube.com/generate_204"
	p.runServiceJob(context.Background(), job)
	if used != a.node {
		t.Fatal("probe did not use subscription configuration")
	}
	if _, ok := p.serviceReadyLocked(a, "youtube", time.Now()); !ok {
		t.Fatal("successful probe not ready")
	}
	if p.serviceChecking != 0 || a.serviceRunning != "" {
		t.Fatal("worker not released")
	}
	if !p.RetestService("youtube", a.node.Key()) {
		t.Fatal("retest rejected")
	}
	if _, ok := p.serviceReadyLocked(a, "youtube", time.Now()); !ok {
		t.Fatal("manual retest removed still-valid sample")
	}
	p.mu.Lock()
	job, ok = p.nextServiceJobLocked(time.Now())
	p.mu.Unlock()
	if !ok || job.probe.Family != "youtube" {
		t.Fatal("manual retest not scheduled")
	}
	p.SetSubscriptionAvailability(nil, nil)
	job.probe.URL = "http://www.youtube.com/generate_204"
	p.runServiceJob(context.Background(), job)
	if _, ok := a.serviceResults["youtube"]; ok {
		t.Fatal("removed subscription restored by in-flight job")
	}
}

func TestServicePoolCheckpoint(t *testing.T) {
	p, a, _ := failoverPool()
	configureServiceTest(t, p, a)
	readyService(a, "openai", 123, time.Now())
	p.checkpointPath = filepath.Join(t.TempDir(), "health.json")
	if err := p.saveHealth(); err != nil {
		t.Fatal(err)
	}
	next, x, _ := failoverPool()
	configureServiceTest(t, next, x)
	if err := next.RestoreHealth(p.checkpointPath); err != nil {
		t.Fatal(err)
	}
	if _, ok := next.serviceReadyLocked(x, "openai", time.Now()); ok {
		t.Fatal("restored node must revalidate health")
	}
	x.restoredUntil = time.Time{}
	if r, ok := next.serviceReadyLocked(x, "openai", time.Now()); !ok || r.LatencyMS != 123 {
		t.Fatalf("service result not restored: %+v", r)
	}
	x.ip = netip.MustParseAddr("9.9.9.9")
	if _, ok := next.serviceReadyLocked(x, "openai", time.Now()); ok {
		t.Fatal("different exit reused result")
	}
}

func TestServicePoolRefreshBeforeExpiration(t *testing.T) {
	p, a, b := failoverPool()
	configureServiceTest(t, p, a, b)
	now := time.Now()
	readyService(a, "openai", 100, now.Add(-50*time.Minute))
	p.mu.Lock()
	job, ok := p.nextServiceJobLocked(now)
	p.mu.Unlock()
	if !ok || job.node != a || job.probe.Family != "openai" {
		t.Fatal("refresh of valid ready exit must precede new work")
	}
	if _, ready := p.serviceReadyLocked(a, "openai", now); !ready {
		t.Fatal("refresh must not remove unexpired ready exit")
	}
}
