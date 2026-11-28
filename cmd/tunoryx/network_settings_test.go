package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNetworkSettingsPersistence(t *testing.T) {
	dir := t.TempDir()
	v := networkSettings{"localhost", 7890, "0.0.0.0", 9090}
	if err := v.validate(); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(networkFile(dir), v); err != nil {
		t.Fatal(err)
	}
	got, err := readNetwork(dir)
	if err != nil || got == nil || *got != v {
		t.Fatalf("%+v %v", got, err)
	}
	c := config{}
	got.apply(&c)
	if networkFromConfig(c) != v {
		t.Fatal(c)
	}
	for _, x := range []networkSettings{{"bad.test", 7890, "127.0.0.1", 9090}, {"127.0.0.1", 7890, "127.0.0.1", 7890}, {"127.0.0.1", 0, "127.0.0.1", 9090}, {"", 7890, "127.0.0.1", 9090}} {
		if x.validate() == nil {
			t.Fatalf("invalid accepted: %+v", x)
		}
	}
}

func TestNetworkSettingsAPI(t *testing.T) {
	dir := t.TempDir()
	m := &customization{primary: 7890, admin: 9090, workers: 16}
	current := defaultCustom(16)
	m.current.Store(&current)
	active := networkSettings{"127.0.0.1", 7890, "127.0.0.1", 9090}
	mux := http.NewServeMux()
	m.networkRoutes(mux, dir, active, false, false, false)
	handler := newAuth("secret").wrap(mux, "127.0.0.1:9090")
	request := func(method string, v any, auth bool) *httptest.ResponseRecorder {
		b, _ := json.Marshal(v)
		r := httptest.NewRequest(method, "http://127.0.0.1:9090/api/settings/network", bytes.NewReader(b))
		if auth {
			testAuth(r, "secret")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := request("GET", nil, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	v := networkSettings{"0.0.0.0", 7890, "127.0.0.1", 9090}
	w := request("PUT", v, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"restartRequired":true`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if got, err := readNetwork(dir); err != nil || got == nil || *got != v {
		t.Fatal(got, err)
	}
	if m.primary != 7890 || m.admin != 9090 {
		t.Fatal("active ports changed")
	}
	bad := v
	bad.ProxyPort = 9090
	if w = request("PUT", bad, true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	current.Listeners = []customListener{{ID: "test", Port: 7892}}
	m.current.Store(&current)
	bad = v
	bad.ProxyPort = 7892
	if w = request("PUT", bad, true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	bad = v
	bad.ProxyHost = "127.0.0.1"
	bad.ProxyPort = ln.Addr().(*net.TCPAddr).Port
	if w = request("PUT", bad, true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if got, _ := readNetwork(dir); got == nil || *got != v {
		t.Fatal("failed update replaced settings")
	}
}

func TestNetworkSettingsEnvPort(t *testing.T) {
	dir := t.TempDir()
	m := &customization{primary: 7890, admin: 9080, workers: 16}
	current := defaultCustom(16)
	m.current.Store(&current)
	active := networkSettings{"127.0.0.1", 7890, "127.0.0.1", 9080}
	saved := active
	saved.DashboardPort = 9090
	saved.DashboardHost = "0.0.0.0"
	m.pendingNetwork = &saved
	mux := http.NewServeMux()
	m.networkRoutes(mux, dir, active, false, true, true)
	request := func(method string, v any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(v)
		r := httptest.NewRequest(method, "http://127.0.0.1:9080/api/settings/network", bytes.NewReader(b))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	w := request("GET", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"dashboardPortManagedByEnv":true`) || !strings.Contains(w.Body.String(), `"dashboardHostManagedByEnv":true`) || strings.Contains(w.Body.String(), `"dashboardHost":"0.0.0.0"`) || !strings.Contains(w.Body.String(), `"restartRequired":false`) || strings.Contains(w.Body.String(), `"dashboardPort":9090`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w := request("PUT", saved); w.Code != 409 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	hostOnly := active
	hostOnly.DashboardHost = "0.0.0.0"
	if w := request("PUT", hostOnly); w.Code != 409 || !strings.Contains(w.Body.String(), "DASHBOARD_HOST") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if got, err := readNetwork(dir); err != nil || got != nil {
		t.Fatal(got, err)
	}
	if w := request("PUT", active); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if got, err := readNetwork(dir); err != nil || got == nil || *got != active {
		t.Fatal(got, err)
	}
}
