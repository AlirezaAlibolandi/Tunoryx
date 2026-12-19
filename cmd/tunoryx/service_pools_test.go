package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"tunoryx/internal/gateway"
)

func TestServicePoolSettingsAPI(t *testing.T) {
	pool := &gateway.Pool{}
	dir := t.TempDir()
	controller, err := newServicePoolController(dir, pool)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	controller.routes(mux)
	request := func(method, path string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(body)))
		return w
	}
	w := request("GET", "/api/service-pools", nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var payload struct {
		Settings gateway.ServicePoolSettings
		Services []gateway.ServicePoolSummary
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil || !payload.Settings.Enabled || len(payload.Services) < 25 {
		t.Fatal(err, payload)
	}
	cfg := gateway.DefaultServicePoolSettings()
	cfg.Families = []string{"youtube"}
	cfg.Strict = false
	b, _ := json.Marshal(cfg)
	if w := request("PUT", "/api/service-pools/settings", b); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	c2, err := newServicePoolController(dir, &gateway.Pool{})
	if err != nil || c2.pool.ServicePoolSettings().Strict {
		t.Fatal("settings not persisted", err)
	}
	if w := request("GET", "/api/service-pools/youtube", nil); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := request("GET", "/api/service-pools/unknown", nil); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/api/service-pools/youtube/retest", nil); w.Code != 202 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/api/service-pools/openai/retest", nil); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/api/service-pools/youtube/retest?id=unknown", nil); w.Code != 400 {
		t.Fatal(w.Code)
	}
	cfg.Families = []string{"unknown"}
	b, _ = json.Marshal(cfg)
	if w := request("PUT", "/api/service-pools/settings", b); w.Code != 400 {
		t.Fatal(w.Code)
	}
}
