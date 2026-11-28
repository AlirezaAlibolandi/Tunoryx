package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"tunoryx/internal/gateway"
	"tunoryx/internal/storage"
)

func testCustomization(t *testing.T) *customization {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	db, e := storage.Open(filepath.Join(dir, "db"))
	if e != nil {
		t.Fatal(e)
	}
	p, e := gateway.New(ctx, db, "https://example.org", 4)
	if e != nil {
		t.Fatal(e)
	}
	s, e := newSources(dir, nil, p)
	if e != nil {
		t.Fatal(e)
	}
	a, e := newProxySettings(dir, "secret-token")
	if e != nil {
		t.Fatal(e)
	}
	m, e := newCustomization(ctx, dir, p, s, a, "127.0.0.1", 7890, 9090, 4)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { cancel(); m.close(); db.Close() })
	return m
}
func freePort(t *testing.T) int {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}
func configRequest(t *testing.T, mux *http.ServeMux, method, path string, v any) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if v != nil {
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		body = strings.NewReader(string(b))
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(method, path, body))
	return w
}
func TestCustomizationRevisionAndListenerLifecycle(t *testing.T) {
	m := testCustomization(t)
	mux := http.NewServeMux()
	m.routes(mux)
	v := redacted(m.current.Load())
	port := freePort(t)
	v.Users = append(v.Users, customUser{Username: "worker", Password: "new-secret", Enabled: true, MaxConnections: 2})
	v.Listeners = append(v.Listeners, customListener{ID: "one", Name: "Test", Host: "127.0.0.1", Port: port, Protocol: "mixed", Enabled: true, Auth: true, Users: []string{"worker"}, MaxConnections: 8})
	w := configRequest(t, mux, "PUT", "/api/customization", v)
	if w.Code != 200 || strings.Contains(w.Body.String(), "new-secret") {
		t.Fatal(w.Code, w.Body.String())
	}
	conn, e := net.DialTimeout("tcp", listenerAddr(v.Listeners[0]), time.Second)
	if e != nil {
		t.Fatal(e)
	}
	conn.SetDeadline(time.Now().Add(time.Second))
	conn.Write([]byte{5, 1, 2})
	b := make([]byte, 2)
	if _, e = io.ReadFull(conn, b); e != nil || b[1] != 2 {
		t.Fatal(b, e)
	}
	conn.Close()
	if configRequest(t, mux, "PUT", "/api/customization", v).Code != 409 {
		t.Fatal("stale update accepted")
	}
	updated := redacted(m.current.Load())
	if updated.Users[0].Password != "" || !updated.Users[0].HasPassword {
		t.Fatal("bad redaction")
	}
	updated.Listeners[0].Enabled = false
	if w = configRequest(t, mux, "PUT", "/api/customization", updated); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if conn, e = net.DialTimeout("tcp", listenerAddr(v.Listeners[0]), time.Second); e == nil {
		conn.Close()
		t.Fatal("disabled listener still accepts")
	}
	if m.current.Load().Users[0].Password != "new-secret" {
		t.Fatal("password lost on redacted update")
	}
	w = configRequest(t, mux, "POST", "/api/customization/restore", map[string]any{"Version": m.current.Load().Version, "Revision": 2})
	if w.Code != 200 || !m.current.Load().Listeners[0].Enabled {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestCustomizationOccupiedPortDoesNotApply(t *testing.T) {
	m := testCustomization(t)
	mux := http.NewServeMux()
	m.routes(mux)
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	v := redacted(m.current.Load())
	v.Listeners = []customListener{{ID: "one", Name: "Occupied", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Protocol: "mixed", Enabled: true, MaxConnections: 8}}
	w := configRequest(t, mux, "PUT", "/api/customization", v)
	if w.Code != 409 || m.current.Load().Version != 1 || len(m.current.Load().Listeners) != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	v.Listeners[0].Host = "0.0.0.0"
	w = configRequest(t, mux, "POST", "/api/customization/validate", v)
	if w.Code != 200 {
		t.Fatal("private-client listener rejected", w.Code, w.Body.String())
	}
}
func TestCustomRuleOrdering(t *testing.T) {
	m := testCustomization(t)
	v := defaultCustom(4)
	policy := gateway.DefaultPolicy()
	policy.Mode = gateway.RoutingSticky
	v.Profiles = append(v.Profiles, customProfile{"telegram", "Test", policy})
	v.Rules = []customRule{{Name: "Exact", Type: "domain", Value: "a.example.com", Profile: "reject", Enabled: true}, {Name: "Suffix", Type: "suffix", Value: "example.com", Profile: "telegram", Enabled: true}}
	_, rule, e := m.decision(&v, "primary", "", "", "a.example.com:443", "")
	if e == nil || rule != "Exact" {
		t.Fatal(rule, e)
	}
	p, rule, e := m.decision(&v, "primary", "", "", "b.example.com:443", "")
	if e != nil || rule != "Suffix" || p.Mode != gateway.RoutingSticky {
		t.Fatal(p, rule, e)
	}
	_, rule, e = m.decision(&v, "primary", "", "", "notexample.com:443", "")
	if e != nil || rule != "" {
		t.Fatal(rule, e)
	}
}
func TestTrafficQuotaPersists(t *testing.T) {
	dir := t.TempDir()
	meter, e := newTrafficMeter(dir)
	if e != nil {
		t.Fatal(e)
	}
	if n := meter.consume("user", 10, 7, true); n != 7 {
		t.Fatal(n)
	}
	if n := meter.consume("user", 10, 7, false); n != 3 {
		t.Fatal(n)
	}
	if e = meter.flush(); e != nil {
		t.Fatal(e)
	}
	restored, e := newTrafficMeter(dir)
	if e != nil || restored.remaining("user", 10) != 0 {
		t.Fatal(e)
	}
	if n := restored.consume("user", 10, 1, true); n != 0 {
		t.Fatal(n)
	}
}
