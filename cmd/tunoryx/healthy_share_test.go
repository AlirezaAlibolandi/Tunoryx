package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"tunoryx/internal/feed"
)

func TestHealthyShareAccessLifecycle(t *testing.T) {
	dir := t.TempDir()
	node, err := feed.Parse("vless://test-uuid@example.org:443?security=tls&type=tcp")
	if err != nil {
		t.Fatal(err)
	}
	native, err := feed.Native([]byte(`{"type":"hysteria2","server":"example.org","server_port":443,"password":"test","tls":{"enabled":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	nodes := []feed.Node{node, native}
	s, err := newHealthyShare(dir, func() []feed.Node { return nodes })
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.routes(mux)
	a := newAuth("session")
	a.account = &adminAccount{}
	h := a.wrap(mux, "127.0.0.1:9090")
	call := func(method, path, body, remote string, admin bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:9090"+path, strings.NewReader(body))
		r.RemoteAddr = remote
		if admin {
			testAuth(r, "session")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const settings = "/api/settings/healthy-share"
	const lan = "192.168.1.5:9000"
	if s.snapshot().Enabled {
		t.Fatal("enabled by default")
	}
	if w := call("GET", settings, "", lan, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call("PUT", settings, `{"enabled":true}`, lan, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w := call("PUT", settings, `{"enabled":true}`, lan, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var status struct {
		Enabled                             bool
		Healthy, Links, Native, Unavailable int
		Paths                               map[string]string
	}
	if json.Unmarshal(w.Body.Bytes(), &status) != nil || !status.Enabled || status.Healthy != 2 || status.Links != 1 || status.Native != 1 || status.Unavailable != 0 {
		t.Fatal("bad status")
	}
	for _, f := range []string{"view", "base64", "text", "json"} {
		if status.Paths[f] != "/share/healthy/"+f {
			t.Fatal("unexpected share path", status.Paths[f])
		}
	}
	path := status.Paths["text"]
	w = call("GET", path, "", lan, false)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "vless://test-uuid") || w.Header().Get("Cache-Control") != "no-store, private" {
		t.Fatal("LAN export failed", w.Code)
	}
	b := call("GET", status.Paths["base64"], "", lan, false)
	decoded, err := base64.StdEncoding.DecodeString(b.Body.String())
	if err != nil || string(decoded) != w.Body.String() {
		t.Fatal("base64 differs")
	}
	j := call("GET", status.Paths["json"], "", lan, false)
	var doc struct{ Outbounds []json.RawMessage }
	if j.Code != 200 || json.Unmarshal(j.Body.Bytes(), &doc) != nil || len(doc.Outbounds) != 1 {
		t.Fatal("native JSON failed")
	}
	view := call("GET", status.Paths["view"], "", lan, false)
	if view.Code != 200 || !strings.Contains(view.Body.String(), "Healthy configurations") || !strings.Contains(view.Body.String(), "test-uuid") {
		t.Fatal("view failed", view.Code)
	}
	if w := call("GET", path, "", "8.8.8.8:9000", false); w.Code != 404 {
		t.Fatal("public peer accepted", w.Code)
	}
	oldPath := "/share/healthy/" + strings.Repeat("0", 64) + "/text"
	if w := call("GET", oldPath, "", lan, true); w.Code != 404 {
		t.Fatal("old token path accepted", w.Code)
	}
	if w := call("GET", "/share/healthy/unknown", "", lan, true); w.Code != 404 {
		t.Fatal("unknown format accepted", w.Code)
	}
	if w := call("POST", path, "", lan, false); w.Code != 401 {
		t.Fatal("write allowed")
	}
	before := s.snapshot()
	reloaded, err := newHealthyShare(dir, s.nodes)
	if err != nil || reloaded.snapshot() != before {
		t.Fatal("persistence failed", err)
	}
	if w := call("PUT", settings, `{"enabled":true,"rotate":true}`, lan, true); w.Code != 400 {
		t.Fatal("obsolete rotate option accepted", w.Code)
	}
	nodes = nil
	if w := call("GET", path, "", lan, false); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatal("stale data exposed")
	}
	if w := call("PUT", settings, `{"enabled":false}`, lan, true); w.Code != 200 || s.snapshot().Enabled {
		t.Fatal("disable failed")
	}
	if w := call("GET", path, "", lan, false); w.Code != 404 {
		t.Fatal("disabled sharing accepted")
	}
	if w := call("PUT", settings, `{"enabled":true}`, lan, true); w.Code != 200 {
		t.Fatal("re-enable failed")
	}
	if w := call("GET", path, "", lan, false); w.Code != 200 {
		t.Fatal("fixed link did not resume", w.Code)
	}
}

func TestHealthyShareLegacySettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "healthy-share.json")
	if err := os.WriteFile(path, []byte(`{"enabled":true,"token":"legacy"}`), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := newHealthyShare(dir, func() []feed.Node { return nil })
	if err != nil || !s.snapshot().Enabled {
		t.Fatal("legacy settings not restored", err)
	}
	if err := s.set(true); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != `{"enabled":true}` {
		t.Fatal("legacy token not removed on save", err)
	}
}
