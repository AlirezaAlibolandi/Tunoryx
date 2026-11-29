package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"tunoryx/internal/gateway"
)

func TestPortalCountryAggregation(t *testing.T) {
	rows := portalCountries([]gateway.Result{{Region: "DE", Status: "healthy", IP: "192.0.2.1", Latency: 100}, {Region: "DE", Status: "healthy", IP: "192.0.2.1", Latency: 200}, {Region: "DE", Status: "failed", IP: "192.0.2.2", Latency: 1}, {Region: "NL", Status: "healthy", IP: "192.0.2.3", Latency: 50}, {Status: "healthy"}})
	if len(rows) != 3 || rows[0].Code != "NL" || rows[1].Count != 2 || rows[1].Unique != 1 || rows[1].Latency != 150 || rows[2].Code != "unknown" {
		t.Fatalf("unexpected countries: %+v", rows)
	}
}
func TestPortalExitHistoryIsolationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	m, err := newClientManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	establish := func(key, route, ip string, fallback, diagnostic bool) {
		t.Helper()
		s, err := m.begin(context.Background(), "192.168.1.2")
		if err != nil {
			t.Fatal(err)
		}
		s.routeKey = key
		s.selectedRoute = route
		s.diagnostic = diagnostic
		s.connect(gateway.Connection{IP: ip, Region: "DE", Protocol: "http", LatencyMS: 85, Fallback: fallback})
		s.finish()
	}
	const key = "primary/user/alice"
	establish(key, "", "192.0.2.1", false, false)
	establish(key, "", "192.0.2.1", false, false)
	establish(key, "mode:latency", "192.0.2.2", false, false)
	establish(key, "mode:latency", "192.0.2.3", true, false)
	establish(key, "mode:latency", "192.0.2.4", false, true)
	establish("primary/user/bob", "", "192.0.2.9", false, false)
	if err := m.flush(); err != nil {
		t.Fatal(err)
	}
	restored, err := newClientManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	history := restored.disk.Clients["192.168.1.2"].RouteHistory
	h := history[key]
	if len(h) != 3 || h[0].Reason != "fallback" || h[1].Reason != "route" || h[2].Reason != "first" || h[0].PreviousIP != "192.0.2.2" || len(history["primary/user/bob"]) != 1 {
		t.Fatalf("unexpected history: %+v", history)
	}
	r := &clientRecord{}
	for i := 0; i < 100; i++ {
		ip := "192.0.2.1"
		if i%2 == 0 {
			ip = "192.0.2.2"
		}
		recordPortalExit(r, key, "", gateway.Connection{IP: ip})
	}
	if len(r.RouteHistory[key]) != 50 {
		t.Fatal("history limit")
	}
}
func TestPortalDiagnosticAccess(t *testing.T) {
	for _, tc := range []struct {
		peer, user    string
		auth, private bool
	}{{"192.168.1.2:1111", "", true, false}, {"8.8.8.8:1111", "", false, false}, {"8.8.8.8:1111", "alice", true, true}} {
		r := httptest.NewRequest(http.MethodPost, "/?diagnostic=1", nil)
		r.RemoteAddr = tc.peer
		w := httptest.NewRecorder()
		(&customization{}).portalDiagnostic(w, r, gateway.Server{PrivateClientsOnly: tc.private}, gateway.ProxyAuth{Enabled: tc.auth}, tc.user)
		if w.Code != 403 {
			t.Fatalf("unexpected response %d for %+v", w.Code, tc)
		}
	}
}
func TestPortalDiagnosticTCPUsesAdmissionAndDial(t *testing.T) {
	var prepared, dialed, wrapped, finished, released bool
	server := gateway.Server{Prepare: func(ctx context.Context, user, target string) (context.Context, func(), error) {
		prepared = gateway.IsPortalDiagnostic(ctx) && gateway.ClientAddress(ctx) == "192.168.1.2:1111" && user == "alice" && target == "api.telegram.org:443"
		return ctx, func() { finished = true }, nil
	}, Dial: func(ctx context.Context, target string) (net.Conn, func(), error) {
		dialed = true
		c, peer := net.Pipe()
		t.Cleanup(func() { peer.Close() })
		return c, func() { released = true }, nil
	}, Wrap: func(ctx context.Context, c net.Conn, user string) net.Conn { wrapped = true; return c }}
	detail, err := portalDialCheck(context.Background(), server, "192.168.1.2:1111", "alice", "api.telegram.org", "", false)
	if err != nil || !strings.Contains(detail, "MTProto") || !prepared || !dialed || !wrapped || !finished || !released {
		t.Fatalf("diagnostic did not use gateway lifecycle: %q %v", detail, err)
	}
}
func TestPortalFeaturesTemplate(t *testing.T) {
	page := usagePage{Listener: "primary", Live: usageLive{Known: true, Route: "mode:latency", History: []portalExitEvent{{IP: "192.0.2.9", Reason: "first"}}}, Selected: "mode:latency", Groups: map[string][]routeOption{"mode": {{"mode:latency", portalModeLabel("latency")}}}, Countries: []portalCountry{{Code: "DE", Count: 2, Unique: 1, Latency: 120}}}
	var body bytes.Buffer
	if err := personalPage.Execute(&body, page); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"mode:latency", "data-code=\"DE\"", "192.0.2.9", "run-diagnostics", "exit-history"} {
		if !strings.Contains(body.String(), s) {
			t.Fatal("missing ", s)
		}
	}
}

func TestPreferredPortalRouteValidation(t *testing.T) {
	options := map[string]bool{"": true, "mode:balanced": true, "region:DE": true, "region:NL": true}
	if !validPortalRoute("regions:NL,DE", options) || !validPortalRoute("mode:balanced", options) || validPortalRoute("regions:NL,US", options) || validPortalRoute("regions:DE,DE", options) {
		t.Fatal("invalid validation result")
	}
}

func TestPortalDiagnosticStream(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		w := httptest.NewRecorder()
		emit, complete := portalCheckWriter(w, streaming)
		emit(portalCheck{Name: "DNS میزبان", OK: true, Millis: 12})
		if streaming && (!w.Flushed || !strings.Contains(w.Body.String(), "DNS")) {
			t.Fatal("result was not flushed")
		}
		if !streaming && w.Body.Len() != 0 {
			t.Fatal("legacy response emitted prematurely")
		}
		emit(portalCheck{Name: "TCP تلگرام", OK: false})
		complete()
		if streaming {
			decoder := json.NewDecoder(w.Body)
			var a, b portalCheck
			var done struct{ Done bool }
			if decoder.Decode(&a) != nil || decoder.Decode(&b) != nil || decoder.Decode(&done) != nil || !a.OK || b.OK || !done.Done {
				t.Fatal("invalid stream")
			}
		} else {
			var rows []portalCheck
			if json.Unmarshal(w.Body.Bytes(), &rows) != nil || len(rows) != 2 || !rows[0].OK || rows[1].OK {
				t.Fatal("invalid legacy response")
			}
		}
	}
}
