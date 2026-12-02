package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type sessionCheckKey struct{}

type auth struct {
	mu        sync.Mutex
	dir       string
	cli       string
	account   *adminAccount
	setupCode string
	sessions  map[string]time.Time
	failures  int
	reset     time.Time
}

func newDashboardAuth(dir, cli string) (*auth, error) {
	account, err := readAdminAccount(dir)
	if err != nil {
		return nil, err
	}
	a := &auth{dir: dir, cli: cli, account: account, sessions: map[string]time.Time{}}
	if account == nil {
		a.setupCode, err = newSetupCode(dir)
	} else if err = os.Remove(filepath.Join(dir, "setup-code")); os.IsNotExist(err) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	return a, nil
}
func (a *auth) configured() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.account != nil }
func (a *auth) limited(w http.ResponseWriter, now time.Time) bool {
	if now.After(a.reset) {
		a.failures = 0
		a.reset = now.Add(time.Minute)
	}
	if a.failures >= 5 {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "try again later", 429)
		return true
	}
	return false
}
func (a *auth) createSession(w http.ResponseWriter, r *http.Request, now time.Time) {
	for id, t := range a.sessions {
		if !now.Before(t) {
			delete(a.sessions, id)
		}
	}
	if c, e := r.Cookie("tunoryx_session"); e == nil {
		delete(a.sessions, c.Value)
	}
	if len(a.sessions) >= 32 {
		http.Error(w, "session limit reached", 429)
		return
	}
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		http.Error(w, "login failed", 500)
		return
	}
	id := hex.EncodeToString(b[:])
	expiry := now.Add(12 * time.Hour)
	a.sessions[id] = expiry
	a.failures = 0
	sessionCookie(w, r, id, expiry)
	w.WriteHeader(204)
}
func (a *auth) setup(w http.ResponseWriter, r *http.Request) {
	var x struct{ Username, Password, Code string }
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&x) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid input", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.account != nil {
		http.Error(w, "setup already completed", 409)
		return
	}
	now := time.Now()
	if a.limited(w, now) {
		return
	}
	if a.setupCode == "" || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(x.Code)), []byte(a.setupCode)) != 1 {
		a.failures++
		http.Error(w, "invalid setup code", 401)
		return
	}
	if !validAdminUsername(x.Username) || !validAdminPassword(x.Password) {
		http.Error(w, "invalid credentials format", 400)
		return
	}
	account, err := makeAdminAccount(x.Username, x.Password)
	if err != nil || saveAdminAccount(a.dir, account) != nil {
		http.Error(w, "unable to save account", 500)
		return
	}
	a.account = account
	a.setupCode = ""
	a.failures = 0
	os.Remove(filepath.Join(a.dir, "setup-code"))
	a.createSession(w, r, now)
}
func localCLI(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	if ip.IsLoopback() {
		return true
	}
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addresses {
		if p, e := netip.ParsePrefix(addr.String()); e == nil && p.Addr().Unmap() == ip {
			return true
		}
	}
	return false
}
func (a *auth) cliAuthorized(r *http.Request) bool {
	return a.cli != "" && localCLI(r) && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+a.cli)) == 1
}
func (a *auth) resetAdmin(w http.ResponseWriter) {
	a.mu.Lock()
	defer a.mu.Unlock()
	code, err := newSetupCode(a.dir)
	if err != nil {
		http.Error(w, "unable to reset account", 500)
		return
	}
	if err = os.Remove(filepath.Join(a.dir, "admin.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		os.Remove(filepath.Join(a.dir, "setup-code"))
		http.Error(w, "unable to reset account", 500)
		return
	}
	a.account = nil
	a.setupCode = code
	a.sessions = map[string]time.Time{}
	a.failures = 0
	a.reset = time.Time{}
	w.WriteHeader(204)
}
func (a *auth) session(r *http.Request) (string, time.Time) {
	c, e := r.Cookie("tunoryx_session")
	if e != nil {
		return "", time.Time{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.sessions[c.Value]
	if !time.Now().Before(t) {
		delete(a.sessions, c.Value)
		return "", time.Time{}
	}
	return c.Value, t
}
func sessionCookie(w http.ResponseWriter, r *http.Request, id string, expiry time.Time) {
	age := int(time.Until(expiry).Seconds())
	if id == "" {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: "tunoryx_session", Value: id, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, Expires: expiry, MaxAge: age})
}
func (a *auth) login(w http.ResponseWriter, r *http.Request) {
	var x struct{ Username, Password string }
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&x) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid input", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.account == nil {
		http.Error(w, "setup required", 409)
		return
	}
	now := time.Now()
	if a.limited(w, now) {
		return
	}
	if !a.account.valid(x.Username, x.Password) {
		a.failures++
		http.Error(w, "invalid credentials", 401)
		return
	}
	a.createSession(w, r, now)
}
func (a *auth) wrap(next http.Handler, addr string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if !dashboardHostAllowed(r, addr) {
			http.Error(w, "host denied", 403)
			return
		}
		mutating := r.Method != "GET" && r.Method != "HEAD"
		origin := r.Header.Get("Origin")
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if mutating && origin != "" && origin != scheme+"://"+r.Host {
			http.Error(w, "origin denied", 403)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/" && origin == scheme+"://"+r.Host {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == "GET" && (r.URL.Path == "/" || r.URL.Path == "/assets/client-route.js" || r.URL.Path == "/assets/client.css" || r.URL.Path == "/login" || r.URL.Path == "/assets/login.js" || r.URL.Path == "/assets/help.js" || r.URL.Path == "/assets/i18n.js" || r.URL.Path == "/assets/i18n-fa.js" || r.URL.Path == "/assets/style.css" || r.URL.Path == "/assets/logo.png" || r.URL.Path == "/assets/brand-banner.png" || r.URL.Path == "/assets/vazirmatn.woff2" || r.URL.Path == "/assets/vazirmatn-OFL.txt") {
			next.ServeHTTP(w, r)
			return
		}
		if (r.Method == "GET" || r.Method == "HEAD") && isHealthySharePath(r.URL.Path) {
			if !a.configured() {
				http.NotFound(w, r)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == "GET" && r.URL.Path == "/api/auth/status" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]bool{"setupRequired": !a.configured()})
			return
		}
		if r.Method == "POST" && (r.URL.Path == "/api/login" || r.URL.Path == "/api/setup") {
			if r.Header.Get("X-Tunoryx-Request") != "1" {
				http.Error(w, "request denied", 403)
				return
			}
			if r.URL.Path == "/api/setup" {
				a.setup(w, r)
			} else {
				a.login(w, r)
			}
			return
		}
		if r.URL.Path == "/api/admin/reset" {
			if r.Method != "POST" || !a.cliAuthorized(r) {
				http.Error(w, "authentication required", 401)
				return
			}
			a.resetAdmin(w)
			return
		}
		if (r.Method == "GET" && r.URL.Path == "/api/status" || r.Method == "POST" && r.URL.Path == "/api/import") && a.cliAuthorized(r) && a.configured() {
			next.ServeHTTP(w, r)
			return
		}
		id, expiry := a.session(r)
		if id == "" {
			if r.URL.Path == "/admin" && r.Method == "GET" {
				http.Redirect(w, r, "/login", 303)
			} else {
				http.Error(w, "authentication required", 401)
			}
			return
		}
		if mutating && r.Header.Get("X-Tunoryx-Request") != "1" {
			http.Error(w, "request denied", 403)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/api/logout" {
			a.mu.Lock()
			delete(a.sessions, id)
			a.mu.Unlock()
			sessionCookie(w, r, "", time.Unix(0, 0))
			w.WriteHeader(204)
			return
		}
		if r.URL.Path == "/api/events" {
			ctx, cancel := context.WithDeadline(r.Context(), expiry)
			defer cancel()
			ctx = context.WithValue(ctx, sessionCheckKey{}, func() bool { _, t := a.session(r); return !t.IsZero() })
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		next.ServeHTTP(w, r)
	})
}
