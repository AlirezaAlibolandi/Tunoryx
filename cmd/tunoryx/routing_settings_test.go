package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"tunoryx/internal/gateway"
)

func TestRoutingSettingsPersistence(t *testing.T) {
	dir := t.TempDir()
	p := &gateway.Pool{}
	s, e := newRoutingSettings(dir, p)
	if e != nil || p.RoutingMode() != gateway.RoutingBalanced {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	s.routes(mux)
	h := newAuth("test-token").wrap(mux, "127.0.0.1:9090")
	req := func(method, body string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:9090/api/settings/routing", strings.NewReader(body))
		if auth {
			testAuth(r, "test-token")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := req("PATCH", `{"mode":"unique"}`, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := req("PATCH", `{"mode":"unknown"}`, true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := req("PATCH", `{"mode":"sticky"}`, true); w.Code != 204 || p.RoutingMode() != gateway.RoutingSticky {
		t.Fatal(w.Code)
	}
	other := &gateway.Pool{}
	if _, e = newRoutingSettings(dir, other); e != nil || other.RoutingMode() != gateway.RoutingSticky {
		t.Fatal(e)
	}
	if w := req("GET", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), "sticky") {
		t.Fatal(w.Code, w.Body.String())
	}
}
