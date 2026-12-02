package gateway

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"tunoryx/internal/feed"
)

func autoContext(user string) context.Context {
	return WithConnectionIdentity(context.WithValue(context.Background(), connectionKey{}, connectionMeta{Client: "192.0.2.1:1234"}), "primary", user)
}

func intelligentEcho(t *testing.T, p *Pool) {
	t.Helper()
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) { return intelligentEchoConn(), nil })
}
func intelligentEchoConn() net.Conn {
	c, peer := net.Pipe()
	go func() { defer peer.Close(); io.Copy(peer, peer) }()
	return c
}
func proveIntelligentResponse(t *testing.T, c net.Conn) {
	t.Helper()
	c.SetDeadline(time.Now().Add(time.Second))
	defer c.SetDeadline(time.Time{})
	if _, err := c.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := io.ReadFull(c, b[:]); err != nil || b[0] != 'x' {
		t.Fatal(b, err)
	}
}

func TestIntelligentClassification(t *testing.T) {
	for _, tc := range []struct{ target, family, behavior string }{
		{"CHATGPT.COM.:443", "openai", "protected"}, {"api.openai.com:443", "openai", "protected"}, {"cdn.oaistatic.com:443", "openai", "protected"}, {"chatgpt.com.example.org:443", "general", "balanced"}, {"notopenai.com:443", "general", "balanced"}, {"api.anthropic.com:443", "anthropic", "protected"}, {"copilot-proxy.githubusercontent.com:443", "copilot", "protected"}, {"r1.googlevideo.com:443", "youtube", "throughput"}, {"www.youtube.com:443", "youtube", "throughput"}, {"api.telegram.org:443", "telegram", "latency"}, {"discord.gg:443", "discord", "latency"}, {"github.com:443", "development", "reliable"}, {"server.test:22", "remote-access", "protected"}, {"1.1.1.1:443", "general", "balanced"},
	} {
		v := classifyService(tc.target)
		if v.Family != tc.family || v.Behavior != tc.behavior || v.Protected != (tc.behavior == "protected") {
			t.Errorf("%s: %+v", tc.target, v)
		}
	}
}

func TestIntelligentAffinityAndServiceIsolation(t *testing.T) {
	p, a, b := failoverPool()
	p.SetRoutingMode(RoutingIntelligent)
	intelligentEcho(t, p)
	ctx := autoContext("alice")
	c, done, err := p.Connect(ctx, "api.openai.com:443")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	defer done()
	proveIntelligentResponse(t, c)
	a.measuredRate = 100000
	b.measuredRate = 20000000
	a.speedAt = time.Now()
	b.speedAt = time.Now()
	b.latency = time.Microsecond
	connect := func(ctx context.Context, target string, want *entry) {
		t.Helper()
		var seen Connection
		ctx = WithConnectionObserver(ctx, func(c Connection) { seen = c })
		c, done, e := p.Connect(ctx, target)
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		defer done()
		proveIntelligentResponse(t, c)
		if seen.IP != want.ip.String() || seen.ProxyID != want.node.Key() {
			t.Fatalf("%s: got %+v, want %s", target, seen, want.node.Host)
		}
	}
	connect(ctx, "chatgpt.com:443", a)
	connect(ctx, "r1.googlevideo.com:443", b)
	connect(autoContext("bob"), "chatgpt.com:443", b)
	connect(WithConnectionIdentity(ctx, "other", "alice"), "api.openai.com:443", b)
	if len(p.autoPins) != 3 {
		t.Fatalf("expected 3 independent pins, got %d", len(p.autoPins))
	}
	if len(p.Connections()) != 1 || p.Connections()[0].Service != "openai" || p.Connections()[0].Behavior != "protected" {
		t.Fatal(p.Connections())
	}
}

func TestIntelligentSameIPFailoverAndFailClosed(t *testing.T) {
	p, a, b := failoverPool()
	p.SetRoutingMode(RoutingIntelligent)
	intelligentEcho(t, p)
	ctx := autoContext("alice")
	c, done, e := p.Connect(ctx, "chatgpt.com:443")
	if e != nil {
		t.Fatal(e)
	}
	proveIntelligentResponse(t, c)
	c.Close()
	done()
	backup := &entry{node: feed.Node{Type: "http", Host: "backup.test", Port: 80}, ip: a.ip, verified: time.Now(), latency: 50 * time.Millisecond}
	p.nodes[backup.node.Key()] = backup
	a.suspect = true
	var got Connection
	c, done, e = p.Connect(WithConnectionObserver(ctx, func(c Connection) { got = c }), "api.openai.com:443")
	if e != nil {
		t.Fatal(e)
	}
	proveIntelligentResponse(t, c)
	c.Close()
	done()
	if got.IP != a.ip.String() || got.ProxyID != backup.node.Key() {
		t.Fatal(got)
	}
	backup.suspect = true
	if _, _, e = p.Connect(ctx, "chatgpt.com:443"); e == nil || p.Stats().ProtectedBlocked != 1 {
		t.Fatal("changed protected IP or missing block metric", e)
	}
	c, done, e = p.Connect(ctx, "www.youtube.com:443")
	if e != nil {
		t.Fatal(e)
	}
	proveIntelligentResponse(t, c)
	c.Close()
	done()
	if p.autoPins[autoRoute(ctx, Policy{Mode: RoutingIntelligent}, "chatgpt.com:443", "").key].IP != a.ip || !p.freshLocked(b) {
		t.Fatal("lost pin or unrelated exit")
	}
}

func TestIntelligentConcurrentFirstDial(t *testing.T) {
	p, a, b := failoverPool()
	p.SetRoutingMode(RoutingIntelligent)
	entered, proceed := make(chan struct{}), make(chan struct{})
	var once sync.Once
	p.engine = dialFunc(func(_ context.Context, n feed.Node, _, _ string) (net.Conn, error) {
		if n.Host != a.node.Host {
			return nil, errors.New("wrong exit")
		}
		once.Do(func() { close(entered); <-proceed })
		c, peer := net.Pipe()
		t.Cleanup(func() { peer.Close() })
		return c, nil
	})
	ctx := autoContext("alice")
	type result struct {
		c    net.Conn
		done func()
		err  error
	}
	results := make(chan result, 2)
	dial := func() { c, done, e := p.Connect(ctx, "api.openai.com:443"); results <- result{c, done, e} }
	go dial()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(proceed)
		t.Fatal("first dial did not start")
	}
	p.mu.Lock()
	b.latency = time.Nanosecond
	p.mu.Unlock()
	go dial()
	close(proceed)
	var rs []result
	for range 2 {
		select {
		case v := <-results:
			if v.err != nil {
				t.Fatal(v.err)
			}
			rs = append(rs, v)
		case <-time.After(5 * time.Second):
			t.Fatal("dial timeout")
		}
	}
	if len(p.autoPins) != 1 {
		t.Fatal("provisional reservation not shared")
	}
	for _, pin := range p.autoPins {
		if pin.confirmed || pin.active != 2 {
			t.Fatal(pin)
		}
	}
	for _, v := range rs {
		v.c.Close()
		v.done()
	}
	if len(p.autoPins) != 0 || len(p.ipUses) != 0 {
		t.Fatal("unconfirmed reservation leaked")
	}

}

func TestIntelligentInitialFailureCanRetryAndPolicyWins(t *testing.T) {
	p, a, b := failoverPool()
	p.SetRoutingMode(RoutingIntelligent)
	ctx := autoContext("alice")
	p.engine = dialFunc(func(_ context.Context, n feed.Node, _, _ string) (net.Conn, error) {
		if n.Host == a.node.Host {
			return nil, errors.New("offline")
		}
		return intelligentEchoConn(), nil
	})
	c, done, e := p.Connect(ctx, "chatgpt.com:443")
	if e != nil {
		t.Fatal(e)
	}
	proveIntelligentResponse(t, c)
	c.Close()
	done()
	r := autoRoute(ctx, Policy{Mode: RoutingIntelligent}, "chatgpt.com:443", "")
	if pin := p.autoPins[r.key]; pin == nil || pin.IP != b.ip || !pin.confirmed {
		t.Fatal(pin)
	}
	policy := DefaultPolicy()
	policy.Mode = RoutingIntelligent
	policy.DenyIPs = []string{b.ip.String()}
	if _, _, e = p.Connect(WithPolicy(ctx, policy), "api.openai.com:443"); e == nil {
		t.Fatal("bypassed deny list")
	}
	policy.DenyIPs = nil
	policy.Regions = []string{"DE"}
	b.country = exitCountry{Code: "NL", Checked: time.Now()}
	if _, _, e = p.Connect(WithPolicy(ctx, policy), "chatgpt.com:443"); e == nil {
		t.Fatal("bypassed country filter")
	}
	policy.Regions = []string{"ZZ"}
	if policy.Validate() == nil {
		t.Fatal("invalid country allowed")
	}
	if autoRoute(ctx, Policy{Mode: RoutingUnique}, "chatgpt.com:443", "").Family != "" || autoRoute(ctx, Policy{Mode: RoutingIntelligent}, "chatgpt.com:443", "lease").Family != "" || autoRoute(WithPortalDiagnostic(ctx, "192.0.2.1:1"), Policy{Mode: RoutingIntelligent}, "chatgpt.com:443", "").Family != "" {
		t.Fatal("override was ignored")
	}
}

func TestIntelligentEvidenceAndCheckpoint(t *testing.T) {
	p, a, b := failoverPool()
	p.SetRoutingMode(RoutingIntelligent)
	intelligentEcho(t, p)
	ctx := autoContext("alice")
	r := autoRoute(ctx, Policy{Mode: RoutingIntelligent}, "api.openai.com:443", "")
	r.region = "DE"
	a.country = exitCountry{Code: "DE", Checked: time.Now()}
	b.country = exitCountry{Code: "NL", Checked: time.Now()}
	for range 10 {
		p.recordServiceLocked(r, a.ip, true)
		other := r
		other.region = "NL"
		p.recordServiceLocked(other, b.ip, false)
	}
	c, done, e := p.Connect(ctx, "chatgpt.com:443")
	if e != nil {
		t.Fatal(e)
	}
	proveIntelligentResponse(t, c)
	c.Close()
	done()
	p.checkpointPath = filepath.Join(t.TempDir(), "health.json")
	if err := p.saveHealth(); err != nil {
		t.Fatal(err)
	}
	q, x, y := failoverPool()
	q.SetRoutingMode(RoutingIntelligent)
	if err := q.RestoreHealth(p.checkpointPath); err != nil {
		t.Fatal(err)
	}
	if pin := q.autoPins[r.key]; pin == nil || pin.IP != a.ip || !pin.confirmed || pin.active != 0 {
		t.Fatal(pin)
	}
	if q.autoEvidence[autoEvidenceKey{IP: a.ip, Family: "openai"}].Samples != 11 || q.autoEvidence[autoEvidenceKey{Region: "DE", Family: "openai"}].Samples != 11 {
		t.Fatal(q.autoEvidence)
	}
	intelligentEcho(t, q)
	if _, _, err := q.Connect(ctx, "api.openai.com:443"); err == nil {
		t.Fatal("protected session used cached, unverified exit")
	}
	x.restoredUntil = time.Time{}
	y.restoredUntil = time.Time{}
	x.verified = time.Now()
	y.verified = time.Now()
	y.latency = time.Nanosecond
	c, done, e = q.Connect(ctx, "api.openai.com:443")
	if e != nil {
		t.Fatal(e)
	}
	proveIntelligentResponse(t, c)
	c.Close()
	done()
	if q.autoPins[r.key].IP != a.ip {
		t.Fatal("pin not restored")
	}
	pin := q.autoPins[r.key]
	pin.Last = time.Now().Add(-autoPinIdle - time.Second)
	if q.currentAutoPinLocked(r, time.Now()) != nil {
		t.Fatal("idle pin did not expire")
	}
}

func TestIntelligentPassiveEvidenceFromTunnel(t *testing.T) {
	p, a, _ := failoverPool()
	p.SetRoutingMode(RoutingIntelligent)
	a.country = exitCountry{Code: "DE", Checked: time.Now()}
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) {
		c, peer := net.Pipe()
		go func() {
			defer peer.Close()
			b := make([]byte, 1)
			if _, err := peer.Read(b); err == nil {
				peer.Write(b)
			}
		}()
		return c, nil
	})
	c, done, e := p.Connect(autoContext("alice"), "chatgpt.com:443")
	if e != nil {
		t.Fatal(e)
	}
	defer done()
	defer c.Close()
	c.SetDeadline(time.Now().Add(time.Second))
	if _, e = c.Write([]byte("x")); e != nil {
		t.Fatal(e)
	}
	b := make([]byte, 1)
	if _, e = c.Read(b); e != nil {
		t.Fatal(e)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if v := p.autoEvidence[autoEvidenceKey{IP: a.ip, Family: "openai"}]; v.Samples != 1 || v.Score != 1 {
		t.Fatal(v)
	}
	if v := p.autoEvidence[autoEvidenceKey{Region: "DE", Family: "openai"}]; v.Samples != 1 || v.Score != 1 {
		t.Fatal(v)
	}
	if p.autoEvidence[autoEvidenceKey{IP: a.ip, Family: "youtube"}].Samples != 0 {
		t.Fatal("evidence leaked between services")
	}
}
