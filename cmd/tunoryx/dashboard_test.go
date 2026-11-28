package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDashboardAssets(t *testing.T) {
	mux := http.NewServeMux()
	dashboardRoutes(mux)
	for path, needle := range map[string]string{"/admin": "Live Connections", "/login": "Sign in", "/assets/style.css": "--mint", "/assets/app.js": "EventSource", "/assets/clients.js": "clientsPage", "/assets/login.js": "/api/login", "/assets/help.js": "TUNORYX / QUICK GUIDE", "/assets/i18n.js": "TunoryxI18n", "/assets/i18n-fa.js": "TunoryxPersian"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), needle) {
			t.Fatal(path, w.Code)
		}
	}
}

func TestHelpAssetBeforeLogin(t *testing.T) {
	mux := http.NewServeMux()
	dashboardRoutes(mux)
	h := newAuth("test-token").wrap(mux, "127.0.0.1:9090")
	for path, want := range map[string]int{"/assets/help.js": 200, "/assets/i18n.js": 200, "/assets/i18n-fa.js": 200, "/assets/app.js": 401, "/assets/clients.js": 401, "/assets/custom.js": 401, "/login": 200} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:9090"+path, nil))
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d", path, w.Code, want)
		}
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") {
			t.Fatal("missing restrictive script policy")
		}
	}
}

func TestFontAssetsBeforeLogin(t *testing.T) {
	mux := http.NewServeMux()
	dashboardRoutes(mux)
	h := newAuth("test-token").wrap(mux, "127.0.0.1:9090")
	for _, name := range []string{"vazirmatn.woff2", "vazirmatn-OFL.txt"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:9090/assets/"+name, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: got %d, want 200", name, w.Code)
		}
		if name == "vazirmatn.woff2" && (w.Header().Get("Content-Type") != "font/woff2" || !strings.HasPrefix(w.Body.String(), "wOF2") || w.Body.Len() < 48) {
			t.Fatal("invalid embedded font response")
		}
		if name == "vazirmatn-OFL.txt" && !strings.Contains(strings.ToUpper(w.Body.String()), "SIL OPEN FONT LICENSE") {
			t.Fatal("missing font license")
		}
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "font-src 'self'") {
			t.Fatal("missing local-only font policy")
		}
	}
}

func TestBrandAssetsBeforeLogin(t *testing.T) {
	mux := http.NewServeMux()
	dashboardRoutes(mux)
	h := newAuth("test-token").wrap(mux, "127.0.0.1:9090")
	for _, name := range []string{"logo.png", "brand-banner.png"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:9090/assets/"+name, nil))
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(w.Body.String(), "\x89PNG\r\n\x1a\n") {
			t.Fatalf("invalid public branding asset %s: %d", name, w.Code)
		}
	}
}
