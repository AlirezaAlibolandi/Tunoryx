package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"tunoryx/internal/gateway"
)

func TestClientIdentityAndPersistentTraffic(t *testing.T) {
	dir := t.TempDir()
	m, e := newClientManager(dir)
	if e != nil {
		t.Fatal(e)
	}
	ip := clientIP("[::ffff:192.168.1.10]:1234")
	if ip != "192.168.1.10" || clientIP("[fe80::1%eth0]:1234") != "fe80::1" {
		t.Fatal(ip)
	}
	a, e := m.begin(context.Background(), ip)
	if e != nil {
		t.Fatal(e)
	}
	a.connect(gateway.Connection{IP: "192.0.2.10", ProxyID: "test", Protocol: "vless"})
	n := a.reserve(100)
	a.account(n, 100, true)
	n = a.reserve(30)
	a.account(n, 20, false)
	a.finish()
	b, e := m.begin(context.Background(), ip)
	if e != nil {
		t.Fatal(e)
	}
	b.finish()
	if e = m.flush(); e != nil {
		t.Fatal(e)
	}
	restored, e := newClientManager(dir)
	if e != nil {
		t.Fatal(e)
	}
	v := restored.disk.Clients[ip]
	if v.Downloaded != 100 || v.Uploaded != 20 || v.Attempts != 2 || v.Established != 1 || v.Failed != 1 || v.Exits["192.0.2.10"].Downloaded != 100 || v.Exits["192.0.2.10"].LastProxyID != "test" {
		t.Fatalf("%+v", v)
	}
	if clientTotal(restored.list()[0].Today) != 120 {
		t.Fatal("daily traffic missing")
	}
}
func TestClientQuotaSharedAcrossConnections(t *testing.T) {
	m, _ := newClientManager(t.TempDir())
	r := m.record("192.168.1.1")
	r.Policy.DailyMiB = 1
	r.Policy.MaxConnections = 8
	var sessions []*clientSession
	for i := 0; i < 8; i++ {
		s, e := m.begin(context.Background(), r.IP)
		if e != nil {
			t.Fatal(e)
		}
		sessions = append(sessions, s)
	}
	if _, e := m.begin(context.Background(), r.IP); e == nil {
		t.Fatal("limit ignored")
	}
	var wg sync.WaitGroup
	for _, s := range sessions {
		wg.Add(1)
		go func(s *clientSession) {
			defer wg.Done()
			defer s.finish()
			for i := 0; i < 100; i++ {
				n := s.reserve(32768)
				if n == 0 {
					return
				}
				s.account(n, n, i%2 == 0)
			}
		}(s)
	}
	wg.Wait()
	if clientTotal(r.trafficCounter) != 1048576 {
		t.Fatal(r.trafficCounter)
	}
	if _, e := m.begin(context.Background(), r.IP); e == nil {
		t.Fatal("exhausted quota accepted")
	}
}
func TestClientCIDRAndApproval(t *testing.T) {
	m, _ := newClientManager(t.TempDir())
	m.disk.Admission = "approval"
	m.disk.Groups = []clientGroup{{ID: "a", Networks: []string{"192.168.1.0/24"}, clientPolicy: clientPolicy{Name: "Lab", MaxConnections: 2, DownloadMbps: 5, DailyMiB: 20}}}
	if _, e := m.begin(context.Background(), "192.168.1.4"); e == nil {
		t.Fatal("new client accepted")
	}
	r := m.disk.Clients["192.168.1.4"]
	r.Approved = true
	r.Policy.MaxConnections = 1
	r.Policy.DownloadMbps = 10
	r.Policy.DailyMiB = 10
	s, e := m.begin(context.Background(), r.IP)
	if e != nil {
		t.Fatal(e)
	}
	if s.policy.MaxConnections != 1 || s.policy.DownloadMbps != 5 || s.policy.DailyMiB != 10 {
		t.Fatal(s.policy)
	}
	if m.disconnectLocked(r.IP) != 1 || s.ctx.Err() == nil {
		t.Fatal("not canceled")
	}
	s.finish()
	r.Policy.Blocked = true
	if _, e = m.begin(context.Background(), r.IP); e == nil {
		t.Fatal("blocked client accepted")
	}
}
func TestClientTunnelActualBytesAndSmallQuota(t *testing.T) {
	m, _ := newClientManager(t.TempDir())
	r := m.record("192.168.1.5")
	r.Policy.DailyMiB = 1
	day := time.Now().UTC().Format("2006-01-02")
	r.Days[day] = trafficCounter{Downloaded: 1048570}
	s, e := m.begin(context.Background(), r.IP)
	if e != nil {
		t.Fatal(e)
	}
	defer s.finish()
	c, peer := net.Pipe()
	defer c.Close()
	defer peer.Close()
	c.SetDeadline(time.Now().Add(time.Second))
	peer.SetDeadline(time.Now().Add(time.Second))
	tunnel := &clientTunnel{Conn: c, s: s}
	done := make(chan struct{})
	go func() {
		defer close(done)
		b := make([]byte, 3)
		if _, e := io.ReadFull(peer, b); e == nil {
			peer.Write([]byte("abc"))
		}
	}()
	read := make(chan int, 1)
	go func() { b := make([]byte, 3); n, _ := io.ReadFull(tunnel, b); read <- n }()
	if n, e := tunnel.Write([]byte("abc")); n != 3 || e != nil {
		t.Fatal(n, e)
	}
	if n := <-read; n != 3 {
		t.Fatal(n)
	}
	<-done
	if r.Downloaded != 3 || r.Uploaded != 3 || s.reserve(1) != 0 {
		t.Fatal(r.trafficCounter)
	}
}
func TestClientRoutesAndAtomicPolicy(t *testing.T) {
	c := testCustomization(t)
	m := c.clients
	ip := "192.168.1.6"
	s, e := m.begin(context.Background(), ip)
	if e != nil {
		t.Fatal(e)
	}
	s.connect(gateway.Connection{IP: "192.0.2.10"})
	m.accountForTest(s)
	mux := http.NewServeMux()
	c.clientRoutes(mux)
	w := configRequest(t, mux, "GET", "/api/clients?sort=today", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), ip) {
		t.Fatal(w.Code, w.Body.String())
	}
	w = configRequest(t, mux, "GET", "/api/clients/"+ip, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "192.0.2.10") {
		t.Fatal(w.Code, w.Body.String())
	}
	payload := map[string]any{"approved": true, "policy": clientPolicy{Name: "Lab", Blocked: true}}
	if w = configRequest(t, mux, "PUT", "/api/clients/"+ip, payload); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	if s.ctx.Err() == nil {
		t.Fatal("not disconnected")
	}
	s.finish()
	if _, e = m.begin(context.Background(), ip); e == nil {
		t.Fatal("block ignored")
	}
	w = configRequest(t, mux, "GET", "/api/clients/export", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Lab") {
		t.Fatal(w.Code, w.Body.String())
	}
	m.flushMu.Lock()
	m.path = filepath.Join(t.TempDir(), "missing", "clients.json")
	m.flushMu.Unlock()
	w = configRequest(t, mux, "PUT", "/api/clients/"+ip, map[string]any{"approved": true, "policy": clientPolicy{Name: "Changed"}})
	if w.Code != 500 || m.list()[0].Policy.Name != "Lab" {
		t.Fatal("failed update was applied")
	}
	_ = os.Remove(m.path)
}
func (m *clientManager) accountForTest(s *clientSession) { n := s.reserve(32); s.account(n, n, true) }
func TestClientGroupsRoutes(t *testing.T) {
	c := testCustomization(t)
	mux := http.NewServeMux()
	c.clientRoutes(mux)
	v := map[string]any{"admission": "approval", "groups": []clientGroup{{ID: "lab", Networks: []string{"192.168.1.0/24"}, clientPolicy: clientPolicy{Name: "Lab", DailyMiB: 2}}}}
	if w := configRequest(t, mux, "PUT", "/api/client-groups", v); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	w := configRequest(t, mux, "GET", "/api/client-groups", nil)
	var d map[string]any
	if e := json.Unmarshal(w.Body.Bytes(), &d); e != nil || d["admission"] != "approval" {
		t.Fatal(w.Body.String(), e)
	}
}

func TestClientUsageResetRequiresInactive(t *testing.T) {
	c := testCustomization(t)
	m := c.clients
	ip := "192.168.1.8"
	s, e := m.begin(context.Background(), ip)
	if e != nil {
		t.Fatal(e)
	}
	m.accountForTest(s)
	mux := http.NewServeMux()
	c.clientRoutes(mux)
	if w := configRequest(t, mux, "POST", "/api/clients/"+ip+"/reset", nil); w.Code != 409 {
		t.Fatal(w.Code)
	}
	s.finish()
	if w := configRequest(t, mux, "POST", "/api/clients/"+ip+"/reset", nil); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	r := m.list()[0]
	if r.Downloaded != 0 || r.Uploaded != 0 || r.Attempts != 0 || r.IP != ip || !r.Approved {
		t.Fatal(r)
	}
}
func TestClientAPIRequiresAdmin(t *testing.T) {
	c := testCustomization(t)
	mux := http.NewServeMux()
	c.clientRoutes(mux)
	h := newAuth("secret-token").wrap(mux, "127.0.0.1:9090")
	for _, path := range []string{"/api/clients", "/api/clients/export", "/api/client-groups"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "http://127.0.0.1:9090"+path, nil)
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatal(path, w.Code)
		}
		testAuth(r, "secret-token")
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(path, w.Code)
		}
	}
}

func TestClientListSortAndPagination(t *testing.T) {
	c := testCustomization(t)
	for i := 1; i <= 105; i++ {
		s, e := c.clients.begin(context.Background(), fmt.Sprintf("192.168.2.%d", i))
		if e != nil {
			t.Fatal(e)
		}
		s.finish()
	}
	mux := http.NewServeMux()
	c.clientRoutes(mux)
	for _, tc := range []struct {
		query, first, last string
		count              int
	}{
		{"sort=ip&order=asc&limit=30", "192.168.2.1", "192.168.2.30", 30},
		{"sort=ip&order=desc&limit=30", "192.168.2.105", "192.168.2.76", 30},
		{"sort=ip&order=asc&offset=100&limit=100", "192.168.2.101", "192.168.2.105", 5},
	} {
		w := configRequest(t, mux, "GET", "/api/clients?"+tc.query, nil)
		var result struct {
			Items []clientSummary `json:"items"`
			Total int             `json:"total"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Total != 105 || len(result.Items) != tc.count || result.Items[0].IP != tc.first || result.Items[len(result.Items)-1].IP != tc.last {
			t.Fatalf("bad page: %s %d %s", tc.query, w.Code, w.Body.String())
		}
	}
}

func TestClientTrafficFollowsRecoveredExit(t *testing.T) {
	m, err := newClientManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.begin(context.Background(), "192.168.1.10")
	if err != nil {
		t.Fatal(err)
	}
	s.connect(gateway.Connection{IP: "192.0.2.10", ProxyID: "first"})
	n := s.reserve(100)
	s.account(n, n, false)
	s.connect(gateway.Connection{IP: "192.0.2.20", ProxyID: "second", Fallback: true})
	n = s.reserve(200)
	s.account(n, n, true)
	s.finish()
	r := m.disk.Clients[s.ip]
	if r.Established != 1 || r.Attempts != 1 || r.Exits["192.0.2.10"].Uploaded != 100 || r.Exits["192.0.2.20"].Downloaded != 200 || r.Uploaded != 100 || r.Downloaded != 200 {
		t.Fatalf("%+v", r)
	}
}
