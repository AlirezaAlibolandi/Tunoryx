package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"tunoryx/internal/logging"
)

func TestLogRoutes(t *testing.T) {
	m, err := logging.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	mux := http.NewServeMux()
	logRoutes(mux, m)
	dashboardRoutes(mux)
	call := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1:9090"+path, strings.NewReader(body))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	for _, path := range []string{"/assets/logs.js", "/api/logs/status", "/api/settings/logs", "/api/logs/traffic", "/api/logs/system", "/api/logs/audit", "/api/logs/statistics", "/api/logs/export?kind=traffic&format=json", "/api/logs/export?kind=system&format=csv"} {
		call("GET", path, "", 200)
	}
	call("GET", "/api/logs/unknown", "", 404)
	call("PATCH", "/api/settings/logs", `{"retention_days":0}`, 400)
	call("PATCH", "/api/settings/logs", `{"traffic_logging":true,"routing_trace":true}`, 200)
	m.Emit(logging.Event{Kind: "traffic", Client: "127.0.0.1", Destination: "example.com:443", Status: "CLOSED", Uploaded: 50, Downloaded: 100})
	deadline := time.Now().Add(5 * time.Second)
	for {
		var result struct {
			Items []logging.Event `json:"items"`
		}
		w := call("GET", "/api/logs/traffic?client=127.0.0.1&status=CLOSED", "", 200)
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Items) == 1 {
			if result.Items[0].Destination != "example.com:443" {
				t.Fatal(result.Items)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("traffic event not persisted")
		}
		time.Sleep(20 * time.Millisecond)
	}
	call("DELETE", "/api/logs/traffic", "", 204)
	w := call("GET", "/api/logs/traffic", "", 200)
	if !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatal(w.Body.String())
	}
	call("DELETE", "/api/logs/system", "", 204)
	call("DELETE", "/api/logs/audit", "", 404)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/logs/stream", nil)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != "event: revision\n" {
		t.Fatalf("stream: %q %v", line, err)
	}
}

func TestLogRoutesRequireAdmin(t *testing.T) {
	m, err := logging.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	mux := http.NewServeMux()
	logRoutes(mux, m)
	a := &auth{sessions: map[string]time.Time{"test-session": time.Now().Add(time.Hour)}}
	handler := a.wrap(mux, "127.0.0.1:9090")
	call := func(method, path, body string, session, header bool, want int) {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1:9090"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:12345"
		if session {
			r.AddCookie(&http.Cookie{Name: "tunoryx_session", Value: "test-session"})
		}
		if header {
			r.Header.Set("X-Tunoryx-Request", "1")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
	}
	for _, path := range []string{"/api/settings/logs", "/api/logs/traffic", "/api/logs/system", "/api/logs/audit", "/api/logs/statistics", "/api/logs/export?kind=traffic", "/api/logs/stream"} {
		call("GET", path, "", false, false, 401)
	}
	call("GET", "/api/settings/logs", "", true, false, 200)
	call("PATCH", "/api/settings/logs", `{"traffic_logging":true}`, true, false, 403)
	call("PATCH", "/api/settings/logs", `{"traffic_logging":true}`, true, true, 200)
}
