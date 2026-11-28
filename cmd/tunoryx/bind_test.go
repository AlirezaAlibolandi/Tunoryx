package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBindAddresses(t *testing.T) {
	for _, x := range []struct{ input, want string }{{"", "127.0.0.1"}, {"localhost", "127.0.0.1"}, {"0.0.0.0", "0.0.0.0"}, {"192.168.1.20", "192.168.1.20"}, {"::", "::"}, {"::1", "::1"}} {
		got, err := bindIP(x.input)
		if err != nil || got != x.want {
			t.Fatalf("%q: %q %v", x.input, got, err)
		}
	}
	for _, x := range []string{"example.com", "127.0.0.1:7890", "224.0.0.1", "255.255.255.255", "fe80::1%eth0"} {
		if _, err := bindIP(x); err == nil {
			t.Fatalf("accepted %s", x)
		}
	}
	if clientEndpoint("0.0.0.0:9090") != "127.0.0.1:9090" || clientEndpoint("[::]:9090") != "[::1]:9090" || bindNetwork("0.0.0.0") != "tcp4" || bindNetwork("::") != "tcp6" {
		t.Fatal("endpoint")
	}
}

func TestDashboardWildcardHostAndOrigin(t *testing.T) {
	h := newAuth("secret").wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }), "0.0.0.0:9090")
	for _, x := range []struct {
		host, local, origin string
		auth                bool
		status              int
	}{
		{"192.168.1.20:9090", "192.168.1.20", "", true, 200},
		{"192.168.1.20:9090", "192.168.1.20", "http://192.168.1.20:9090", true, 200},
		{"192.168.1.20:9090", "192.168.1.20", "http://evil.example", true, 403},
		{"192.168.1.20:9090", "192.168.1.20", "", false, 401},
		{"evil.example:9090", "192.168.1.20", "", true, 403},
		{"192.168.1.21:9090", "192.168.1.20", "", true, 403},
		{"192.168.1.20:9091", "192.168.1.20", "", true, 403},
		{"localhost:9090", "127.0.0.1", "", true, 200},
	} {
		r := httptest.NewRequest("POST", "http://"+x.host+"/api/status", nil)
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(x.local), Port: 9090}))
		if x.auth {
			testAuth(r, "secret")
		}
		if x.origin != "" {
			r.Header.Set("Origin", x.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != x.status {
			t.Errorf("%s: got %d want %d", x.host, w.Code, x.status)
		}
	}
}

func TestDashboardIPv6Bind(t *testing.T) {
	r := httptest.NewRequest("GET", "http://[::1]:9090/api/status", nil)
	if !dashboardHostAllowed(r, "[::1]:9090") {
		t.Fatal("IPv6 loopback denied")
	}
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("::1"), Port: 9090}))
	if !dashboardHostAllowed(r, "[::]:9090") {
		t.Fatal("IPv6 wildcard denied")
	}
}
