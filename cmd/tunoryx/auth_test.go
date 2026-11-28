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
	"time"
)

func newAuth(token string) *auth {
	return &auth{sessions: map[string]time.Time{token: time.Now().Add(time.Hour)}}
}
func testAuth(r *http.Request, token string) {
	r.AddCookie(&http.Cookie{Name: "tunoryx_session", Value: token})
	r.Header.Set("X-Tunoryx-Request", "1")
}
func TestFirstRunLifecycle(t *testing.T) {
	dir := t.TempDir()
	cli, err := cliSecret(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := newDashboardAuth(dir, cli)
	if err != nil {
		t.Fatal(err)
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	h := a.wrap(next, "127.0.0.1:9090")
	request := func(method, path, body string, c *http.Cookie, header, bearer, remote bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:9090"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:50000"
		if remote {
			r.RemoteAddr = "192.0.2.20:50000"
		}
		if c != nil {
			r.AddCookie(c)
		}
		if header {
			r.Header.Set("X-Tunoryx-Request", "1")
		}
		if bearer {
			r.Header.Set("Authorization", "Bearer "+cli)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := request("GET", "/api/auth/status", "", nil, false, false, false); w.Code != 200 || !strings.Contains(w.Body.String(), `"setupRequired":true`) || strings.Contains(w.Body.String(), a.setupCode) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("GET", "/admin", "", nil, false, false, false); w.Code != 303 {
		t.Fatal(w.Code)
	}
	if w := request("GET", "/api/status", "", nil, false, true, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	code := a.setupCode
	payload := func(code, password string) string {
		b, _ := json.Marshal(map[string]string{"Username": "operator", "Password": password, "Code": code})
		return string(b)
	}
	if w := request("POST", "/api/setup", payload(code, "six123"), nil, false, false, true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/api/setup", payload("wrong", "six123"), nil, true, false, true); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/api/setup", payload(code, "short"), nil, true, false, true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/api/login", `{"Username":"operator","Password":"six123"}`, nil, true, false, true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	w := request("POST", "/api/setup", payload(code, "six123"), nil, true, false, true)
	if w.Code != 204 || len(w.Result().Cookies()) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatal("cookie policy")
	}
	if _, err := os.Stat(filepath.Join(dir, "setup-code")); !os.IsNotExist(err) {
		t.Fatal("setup code not removed")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "admin.json"))
	if err != nil || strings.Contains(string(raw), "six123") {
		t.Fatal("password stored in plaintext", err)
	}
	if w := request("POST", "/api/setup", payload(code, "another password"), nil, true, false, true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := request("GET", "/api/status", "", c, false, false, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/api/import", "", c, false, false, true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := request("GET", "/api/status", "", nil, false, true, false); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := request("GET", "/api/status", "", nil, false, true, true); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := request("GET", "/api/settings/proxy", "", nil, false, true, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/api/logout", "", c, true, false, true); w.Code != 204 {
		t.Fatal(w.Code)
	}
	if w := request("GET", "/api/status", "", c, false, false, true); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w = request("POST", "/api/login", `{"Username":"operator","Password":"incorrect"}`, nil, true, false, true)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	w = request("POST", "/api/login", `{"Username":"operator","Password":"six123"}`, nil, true, false, true)
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
	c = w.Result().Cookies()[0]
	if w := request("POST", "/api/admin/reset", "", c, true, false, true); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/api/admin/reset", "", nil, false, true, true); w.Code != 401 {
		t.Fatal(w.Code)
	}
	restarted, err := newDashboardAuth(dir, cli)
	if err != nil {
		t.Fatal(err)
	}
	h = restarted.wrap(next, "127.0.0.1:9090")
	if w := request("GET", "/api/status", "", c, false, false, true); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w = request("POST", "/api/login", `{"Username":"operator","Password":"six123"}`, nil, true, false, true)
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	c = w.Result().Cookies()[0]
	if w := request("POST", "/api/admin/reset", "", nil, false, true, false); w.Code != 204 {
		t.Fatal(w.Code)
	}
	if w := request("GET", "/api/status", "", c, false, false, true); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := request("POST", "/api/setup", payload(code, "six123"), nil, true, false, true); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if restarted.setupCode == "" || restarted.setupCode == code {
		t.Fatal("reset did not rotate code")
	}
}
func TestConcurrentSetup(t *testing.T) {
	a, err := newDashboardAuth(t.TempDir(), "cli-secret")
	if err != nil {
		t.Fatal(err)
	}
	code := a.setupCode
	h := a.wrap(http.NotFoundHandler(), "127.0.0.1:9090")
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, _ := json.Marshal(map[string]string{"Username": "admin", "Password": "long safe password", "Code": code})
			r := httptest.NewRequest("POST", "http://127.0.0.1:9090/api/setup", strings.NewReader(string(b)))
			r.Header.Set("X-Tunoryx-Request", "1")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			results <- w.Code
		}()
	}
	wg.Wait()
	close(results)
	counts := map[int]int{}
	for code := range results {
		counts[code]++
	}
	if counts[204] != 1 || counts[409] != 1 {
		t.Fatal(counts)
	}
}
func TestSetupRateAndOrigin(t *testing.T) {
	a, err := newDashboardAuth(t.TempDir(), "cli-secret")
	if err != nil {
		t.Fatal(err)
	}
	h := a.wrap(http.NotFoundHandler(), "127.0.0.1:9090")
	for i := 0; i < 7; i++ {
		r := httptest.NewRequest("POST", "http://127.0.0.1:9090/api/setup", strings.NewReader(`{"Username":"admin","Password":"long safe password","Code":"wrong"}`))
		r.Header.Set("X-Tunoryx-Request", "1")
		if i == 0 {
			r.Header.Set("Origin", "http://evil.example")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		want := 401
		if i == 0 {
			want = 403
		}
		if i == 6 {
			want = 429
		}
		if w.Code != want {
			t.Fatal(i, w.Code, want)
		}
	}
}
func TestCredentialSeparationAndMigration(t *testing.T) {
	dir := t.TempDir()
	legacy := strings.Repeat("a", 48)
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte(legacy+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cli, err := cliSecret(dir)
	if err != nil || cli == legacy {
		t.Fatal("CLI not independent", err)
	}
	p, err := initialProxyPassword(dir)
	if err != nil || p != legacy {
		t.Fatal("legacy proxy not preserved", err)
	}
	fresh := t.TempDir()
	p, err = initialProxyPassword(fresh)
	if err != nil || len(p) != 48 {
		t.Fatal(err)
	}
	cli, err = cliSecret(fresh)
	if err != nil || cli == p {
		t.Fatal("fresh secrets overlap", err)
	}
	a, err := newDashboardAuth(dir, cli)
	if err != nil || a.configured() {
		t.Fatal("legacy account should require setup", err)
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1:9090/api/status", nil)
	r.SetBasicAuth("tunoryx", legacy)
	w := httptest.NewRecorder()
	a.wrap(http.NotFoundHandler(), "127.0.0.1:9090").ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("old admin credentials accepted", w.Code)
	}
}

func TestAdminPasswordMinimum(t *testing.T) {
	for _, tc := range []struct {
		password string
		valid    bool
	}{{"12345", false}, {"123456", true}, {"۱۲۳۴۵", false}, {"۱۲۳۴۵۶", true}, {strings.Repeat("a", 256), true}, {strings.Repeat("a", 257), false}, {"12345\n", false}} {
		if validAdminPassword(tc.password) != tc.valid {
			t.Errorf("unexpected validation for %q", tc.password)
		}
	}
}
