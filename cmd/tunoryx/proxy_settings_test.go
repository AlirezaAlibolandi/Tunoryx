package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestProxySettingsPersistenceAndAdminSeparation(t *testing.T) {
	dir := t.TempDir()
	s, err := newProxySettings(dir, "admin-secret")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.routes(mux, "127.0.0.1", 7890, "127.0.0.1:9090")
	h := newAuth("admin-secret").wrap(mux, "127.0.0.1:9090")
	req := func(method, body, pw string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:9090/api/settings/proxy", strings.NewReader(body))
		if pw != "" {
			testAuth(r, pw)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := req("GET", "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := req("PATCH", `{"enabled":false}`, ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := req("GET", "", "admin-secret"); w.Code != 200 || strings.Contains(w.Body.String(), "admin-secret") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := req("PATCH", `{"enabled":false}`, "admin-secret"); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	if s.snapshot().Enabled {
		t.Fatal("not disabled")
	}
	if w := req("PATCH", `{"enabled":true,"username":"custom","password":"proxy-secret"}`, "admin-secret"); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := req("GET", "", "proxy-secret"); w.Code != 401 {
		t.Fatal("proxy password accepted for dashboard")
	}
	if w := req("PATCH", `{"username":"bad+user"}`, "admin-secret"); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := req("PATCH", `{"enabled":false,"typo":1}`, "admin-secret"); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := req("PATCH", `{"password":""}`, "admin-secret"); w.Code != 204 {
		t.Fatal(w.Code)
	}
	if w := req("PATCH", `{"enabled":false}`, "admin-secret"); w.Code != 204 {
		t.Fatal(w.Code)
	}
	restored, err := newProxySettings(dir, "different-admin-token")
	if err != nil {
		t.Fatal(err)
	}
	p := restored.snapshot()
	if p.Enabled || p.Username != "custom" || p.Password != "proxy-secret" {
		t.Fatal("settings not restored")
	}
	w := req("GET", "", "admin-secret")
	var data map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || data["password"] != nil || data["enabled"] != false || data["username"] != "custom" {
		t.Fatal("invalid settings response")
	}
	if err = os.Remove(s.file); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(s.file, 0700); err != nil {
		t.Fatal(err)
	}
	if w := req("PATCH", `{"enabled":true}`, "admin-secret"); w.Code != 500 || s.snapshot().Enabled {
		t.Fatal("failed persistence changed runtime")
	}
}

func TestProxySettingsConcurrentSnapshots(t *testing.T) {
	s, err := newProxySettings(t.TempDir(), "initial")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.routes(mux, "127.0.0.1", 7890, "127.0.0.1:9090")
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				p := s.snapshot()
				if !validProxyCredentials(p.Username, p.Password) {
					t.Error("invalid snapshot")
				}
			}
		}()
	}
	for _, body := range []string{`{"enabled":false}`, `{"enabled":true,"username":"new","password":"new-secret"}`, `{"enabled":false}`} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("PATCH", "/api/settings/proxy", strings.NewReader(body)))
		if w.Code != 204 {
			t.Fatal(w.Code)
		}
	}
	wg.Wait()
}

func TestInvalidProxySettingsFailsClosed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "proxy-settings.json"), []byte(`{"enabled":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := newProxySettings(dir, "secret"); err == nil {
		t.Fatal("malformed settings accepted")
	}
}

func TestProxySettingsBindAddresses(t *testing.T) {
	s, err := newProxySettings(t.TempDir(), "secret")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.routes(mux, "0.0.0.0", 7890, "192.168.1.20:9090")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/settings/proxy", nil))
	var data map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data["client_address"] == "127.0.0.1:7890" || data["client_address"] == "0.0.0.0:7890" {
		t.Fatal(data)
	}
	if data["address"] != "0.0.0.0:7890" || data["dashboard_address"] != "192.168.1.20:9090" {
		t.Fatal(data)
	}
}
