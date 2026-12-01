package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"tunoryx/internal/gateway"
)

func TestSubscriptionLifecycleOwnership(t *testing.T) {
	m := testCustomization(t)
	s := m.sources
	shared := "http://shared.example.org:1234"
	one := "http://one.example.org:1234"
	two := "http://two.example.org:1234"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/one":
			w.Write([]byte(shared + "\n" + one))
		case "/two":
			w.Write([]byte(shared + "\n" + two))
		default:
			w.Write([]byte(two))
		}
	}))
	defer server.Close()
	s.client = server.Client()
	mux := http.NewServeMux()
	s.routes(mux)
	for _, path := range []string{"/one", "/two"} {
		w := configRequest(t, mux, "POST", "/api/sources", map[string]string{"URL": server.URL + path})
		if w.Code != 202 {
			t.Fatal(w.Code, w.Body.String())
		}
		s.fetch(context.Background(), s.items[len(s.items)-1])
	}
	a, b := s.items[0], s.items[1]
	oldID := a.ID
	oldIDs := append([]string(nil), a.ids...)
	if len(oldIDs) != 2 || len(b.ids) != 2 || len(s.managed) != 3 {
		t.Fatal(oldIDs, b.ids, s.managed)
	}
	w := configRequest(t, mux, "PATCH", "/api/sources/"+oldID, map[string]string{"URL": server.URL + "/new", "Name": "Updated"})
	if w.Code != 204 || a.ID != oldID || a.Name != "Updated" {
		t.Fatal(w.Code, w.Body.String())
	}
	if s.pool.Progress(oldIDs).Disabled != 1 {
		t.Fatal("shared membership lost")
	}
	s.fetch(context.Background(), a)
	if _, e := s.importManual(shared); e != nil {
		t.Fatal(e)
	}
	ids := append([]string(nil), b.ids...)
	if w = configRequest(t, mux, "DELETE", "/api/sources/"+b.ID, nil); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	if s.pool.Progress(ids).Disabled != 0 {
		t.Fatal("manual/shared configuration disabled")
	}
	restored, e := newSources(filepath.Dir(s.file), nil, s.pool)
	if e != nil || len(restored.items) != 1 || restored.items[0].ID != oldID {
		t.Fatal(e)
	}
	w = configRequest(t, mux, "GET", "/api/sources/"+oldID, nil)
	if strings.Contains(w.Body.String(), "/new") {
		t.Fatal("private URL leaked")
	}
}

func TestClientLifecycleArchiveDelete(t *testing.T) {
	m := testCustomization(t)
	mux := http.NewServeMux()
	m.routes(mux)
	ip := "192.168.1.23"
	path := "/api/clients/" + ip
	s, e := m.clients.begin(context.Background(), ip)
	if e != nil {
		t.Fatal(e)
	}
	if w := configRequest(t, mux, "DELETE", path, nil); w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := configRequest(t, mux, "POST", path+"/archive", map[string]bool{"archived": true}); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	if s.ctx.Err() == nil {
		t.Fatal("session not canceled")
	}
	s.finish()
	if _, e = m.clients.begin(context.Background(), ip); e == nil {
		t.Fatal("archived client admitted")
	}
	w := configRequest(t, mux, "GET", "/api/clients?status=archived", nil)
	if !strings.Contains(w.Body.String(), ip) {
		t.Fatal(w.Body.String())
	}
	if w = configRequest(t, mux, "POST", path+"/archive", map[string]bool{"archived": false}); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	s, e = m.clients.begin(context.Background(), ip)
	if e != nil {
		t.Fatal(e)
	}
	s.finish()
	if w = configRequest(t, mux, "DELETE", path+"?block=1", nil); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, e = m.clients.begin(context.Background(), ip); e == nil {
		t.Fatal("deleted client not blocked")
	}
}

func TestRoutingDraftPreviewActions(t *testing.T) {
	m := testCustomization(t)
	mux := http.NewServeMux()
	m.routes(mux)
	v := m.current.Load()
	rules := []customRule{{Name: "Block example", Type: "domain", Value: "example.com", Profile: "reject", Enabled: true}, {Name: "Direct example", Type: "suffix", Value: "example.com", Profile: "@direct", Enabled: true}, {Name: "OpenAI", Type: "service", Value: "openai", Profile: "@intelligent", Enabled: true}}
	for target, action := range map[string]string{"example.com:443": "reject", "cdn.example.com:443": "direct", "api.openai.com:443": "intelligent"} {
		w := configRequest(t, mux, "POST", "/api/routing/preview", map[string]any{"version": v.Version, "rules": rules, "target": target})
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"action":"`+action+`"`) {
			t.Fatal(target, w.Code, w.Body.String())
		}
	}
	if m.current.Load() != v {
		t.Fatal("preview mutated config")
	}
	copyV := *v
	copyV.Rules = rules
	p, _, e := m.decision(&copyV, "primary", "", "", "cdn.example.com:443", "")
	if e != nil || !p.Direct {
		t.Fatal(p, e)
	}
	p, _, e = m.decision(&copyV, "primary", "", "", "api.openai.com:443", "")
	if e != nil || p.Mode != gateway.RoutingIntelligent {
		t.Fatal(p, e)
	}
}
