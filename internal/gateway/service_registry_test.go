package gateway

import (
	"net"
	"strings"
	"testing"
)

func TestServiceRegistryCoverage(t *testing.T) {
	families := map[string]bool{}
	domains := map[string]string{}
	for _, rule := range serviceRules {
		if rule.family == "" || families[rule.family] || len(rule.suffixes) == 0 {
			t.Fatalf("invalid or duplicate family: %s", rule.family)
		}
		families[rule.family] = true
		switch rule.behavior {
		case "protected", "throughput", "latency", "reliable", "balanced":
		default:
			t.Fatalf("unknown behavior %q", rule.behavior)
		}
		if !knownServiceFamily(rule.family) {
			t.Fatalf("family %q cannot restore evidence", rule.family)
		}
		for _, suffix := range rule.suffixes {
			if !validServiceHost(suffix) || !strings.Contains(suffix, ".") {
				t.Fatalf("invalid suffix %q", suffix)
			}
			if old, exists := domains[suffix]; exists {
				t.Fatalf("duplicate suffix %q: %s and %s", suffix, old, rule.family)
			}
			domains[suffix] = rule.family
			want := serviceBehavior{rule.family, rule.behavior, rule.behavior == "protected"}
			for _, host := range []string{suffix, "test-registry-subdomain." + suffix, strings.ToUpper(suffix) + "."} {
				if got := classifyService(net.JoinHostPort(host, "443")); got != want {
					t.Errorf("%q: got %+v want %+v", host, got, want)
				}
			}
		}
	}
	if len(families) < 100 || len(domains) < 300 || len(serviceIndex) != len(domains) {
		t.Fatalf("unexpected coverage: %d families, %d suffixes, %d indexed", len(families), len(domains), len(serviceIndex))
	}
	if knownServiceFamily("unregistered-service") {
		t.Fatal("unknown family accepted")
	}
	t.Logf("%d service families, %d unique domain suffixes", len(families), len(domains))
}

func TestServiceRegistrySpecificityAndUnknown(t *testing.T) {
	cases := []struct{ target, family, behavior string }{
		{"copilot-proxy.githubusercontent.com:443", "copilot", "protected"},
		{"raw.githubusercontent.com:443", "development", "reliable"},
		{"docker.pkg.github.com:443", "container-registry", "throughput"},
		{"ghcr.io:443", "container-registry", "throughput"},
		{"api-inference.huggingface.co:443", "huggingface-inference", "protected"},
		{"router.huggingface.co:443", "huggingface-inference", "protected"},
		{"huggingface.co:443", "huggingface", "throughput"},
		{"gemini.google.com:443", "gemini", "protected"},
		{"generativelanguage.googleapis.com:443", "gemini", "protected"},
		{"drive.googleapis.com:443", "google-drive", "throughput"},
		{"youtubei.googleapis.com:443", "youtube", "throughput"},
		{"accounts.google.com:443", "authentication", "protected"},
		{"api2.cursor.sh:443", "cursor", "protected"},
		{"api.manus.ai:443", "manus", "protected"},
		{"api.moonshot.ai:443", "kimi", "protected"},
		{"api.z.ai:443", "z-ai", "protected"},
		{"registry.npmjs.org:443", "npm", "throughput"},
		{"files.pythonhosted.org:443", "pypi", "throughput"},
		{"proxy.golang.org:443", "go-modules", "throughput"},
		{"pub.dev:443", "flutter", "throughput"},
		{"registry-1.docker.io:5000", "container-registry", "throughput"},
		{"chat.whatsapp.net:5222", "whatsapp", "latency"},
		{"teams.cloud.microsoft:443", "teams", "latency"},
		{"r1.googlevideo.com:8443", "youtube", "throughput"},
		{"server.test:22", "remote-access", "protected"},
		{"server.test:5900", "remote-access", "protected"},
		{"server.test:5986", "remote-access", "protected"},
		{"[2001:db8::1]:3389", "remote-access", "protected"},
		{"github.com:22", "remote-access", "protected"},
		{"challenges.cloudflare.com:443", "general", "balanced"},
		{"customer.cloudfront.net:443", "general", "balanced"},
		{"tenant.azurewebsites.net:443", "general", "balanced"},
		{"storage.googleapis.com:443", "general", "balanced"},
		{"js.intercomcdn.com:443", "general", "balanced"},
		{"foo.googleapis.com:443", "general", "balanced"},
		{"x.com:443", "x-social", "balanced"},
		{"notcursor.com:443", "general", "balanced"},
		{"cursor.com.example.org:443", "general", "balanced"},
		{"..cursor.com:443", "general", "balanced"},
		{"bad_name.cursor.com:443", "general", "balanced"},
		{"cursor.com:0", "general", "balanced"},
		{"cursor.com:65536", "general", "balanced"},
		{"cursor.com:https", "general", "balanced"},
		{"cursor.com", "general", "balanced"},
		{":22", "general", "balanced"},
	}
	for _, tc := range cases {
		if got := classifyService(tc.target); got != (serviceBehavior{tc.family, tc.behavior, tc.behavior == "protected"}) {
			t.Errorf("%s: %+v", tc.target, got)
		}
	}
}

func TestServiceRegistryTelegramNetworks(t *testing.T) {
	for _, prefix := range telegramNetworks {
		if got := classifyService(net.JoinHostPort(prefix.Addr().String(), "443")); got != (serviceBehavior{"telegram", "latency", false}) {
			t.Errorf("%s: %+v", prefix, got)
		}
	}
	for _, host := range []string{"149.154.159.255", "149.154.176.0", "91.108.3.255", "91.108.24.0", "2001:b28:f23e::1", "2001:db8::1", "1.1.1.1"} {
		if got := classifyService(net.JoinHostPort(host, "443")); got.Family != "general" {
			t.Errorf("outside Telegram range %s: %+v", host, got)
		}
	}
	if got := classifyService("[::ffff:149.154.167.51]:80"); got.Family != "telegram" {
		t.Fatal(got)
	}
}

func TestServiceRegistryProtectedAffinity(t *testing.T) {
	ctx := autoContext("alice")
	policy := Policy{Mode: RoutingIntelligent}
	cursor := autoRoute(ctx, policy, "api2.cursor.sh:443", "")
	cursorAuth := autoRoute(ctx, policy, "authenticate.cursor.sh:443", "")
	gemini := autoRoute(ctx, policy, "gemini.google.com:443", "")
	geminiAPI := autoRoute(ctx, policy, "generativelanguage.googleapis.com:443", "")
	hf := autoRoute(ctx, policy, "router.huggingface.co:443", "")
	hfDownload := autoRoute(ctx, policy, "huggingface.co:443", "")
	if cursor.key == "" || cursor.key != cursorAuth.key || gemini.key == "" || gemini.key != geminiAPI.key || cursor.key == gemini.key || hf.key == "" || hfDownload.Protected || hfDownload.key != "" {
		t.Fatal("wrong service affinity", cursor, cursorAuth, gemini, geminiAPI, hf, hfDownload)
	}
	if autoRoute(autoContext("bob"), policy, "api2.cursor.sh:443", "").key == cursor.key {
		t.Fatal("pin shared across users")
	}
	if autoRoute(ctx, Policy{Mode: RoutingUnique}, "api2.cursor.sh:443", "").Family != "" {
		t.Fatal("explicit policy bypassed")
	}
}

func BenchmarkServiceRegistryLookup(b *testing.B) {
	targets := []string{"api2.cursor.sh:443", "r3.googlevideo.com:443", "registry-1.docker.io:5000", "[2001:b28:f23c::1]:443", "unknown.example.org:443"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = classifyService(targets[i%len(targets)])
	}
}
