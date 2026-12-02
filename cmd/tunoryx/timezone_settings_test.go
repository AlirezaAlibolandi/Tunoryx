package main

import (
	"bytes"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTimezoneSettingsPersistence(t *testing.T) {
	dir := t.TempDir()
	s, err := newTimezoneSettings(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.location().String() != "UTC" {
		t.Fatal(s.location())
	}
	for _, name := range []string{"Asia/Tehran", "Europe/Berlin", "America/New_York", "Asia/Kolkata"} {
		if err = s.set(name); err != nil {
			t.Fatal(name, err)
		}
		loaded, e := newTimezoneSettings(dir)
		if e != nil || loaded.location().String() != name {
			t.Fatal(name, e)
		}
	}
	for _, bad := range []string{"", "Local", "Not/A_Zone", "../UTC", "/etc/localtime", "Asia/Tehran\x00"} {
		if err = s.set(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
		if s.location().String() != "Asia/Kolkata" {
			t.Fatal("invalid setting applied")
		}
	}
	s.path = filepath.Join(dir, "missing", "timezone-settings.json")
	if err = s.set("UTC"); err == nil || s.location().String() != "Asia/Kolkata" {
		t.Fatal("failed save changed the active time zone")
	}
}

func TestTimezoneSettingsAPI(t *testing.T) {
	s, err := newTimezoneSettings(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.routes(mux)
	h := newAuth("secret-token").wrap(mux, "127.0.0.1:9090")
	request := func(method, body string, authenticated, header bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:9090/api/settings/timezone", strings.NewReader(body))
		if authenticated {
			r.AddCookie(&http.Cookie{Name: "tunoryx_session", Value: "secret-token"})
		}
		if header {
			r.Header.Set("X-Tunoryx-Request", "1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, method := range []string{"GET", "PUT"} {
		if w := request(method, `{"timeZone":"Asia/Tehran"}`, false, true); w.Code != 401 {
			t.Fatal(method, w.Code)
		}
	}
	if w := request("PUT", `{"timeZone":"Asia/Tehran"}`, true, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, body := range []string{`{"timeZone":"Bogus/Zone"}`, `{"timeZone":"UTC","extra":1}`, `{"timeZone":"UTC"}{}`, `{}`} {
		if w := request("PUT", body, true, true); w.Code != 400 {
			t.Fatal(body, w.Code)
		}
	}
	if w := request("PUT", `{"timeZone":"Asia/Tehran"}`, true, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w := request("GET", "", true, false)
	var v timezoneValue
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.TimeZone != "Asia/Tehran" {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestTimezoneConcurrentUpdates(t *testing.T) {
	dir := t.TempDir()
	s, err := newTimezoneSettings(dir)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, name := range []string{"UTC", "Asia/Tehran", "Europe/Berlin", "America/New_York"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				if err := s.set(name); err != nil {
					t.Error(err)
				}
				_ = s.location().String()
			}
		}()
	}
	wg.Wait()
	loaded, err := newTimezoneSettings(dir)
	if err != nil || loaded.location().String() != s.location().String() {
		t.Fatal("stored and active time zones differ", err)
	}
}

func TestTimezonePortalRendering(t *testing.T) {
	loc, err := validateTimezone("Asia/Tehran")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	if got := portalDisplayTime(at, loc); got != "2026-12-02 13:30 +03:30" {
		t.Fatal(got)
	}
	page := usagePage{Listener: "primary", Proxy: true, DisplayLocation: loc, Live: usageLive{Known: true, TimeZone: loc.String(), History: []portalExitEvent{{IP: "192.0.2.9", At: at}}}}
	var body bytes.Buffer
	if err := personalPage.Execute(&body, page); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body.String(), `data-time-zone="Asia/Tehran"`) || !strings.Contains(html.UnescapeString(body.String()), "2026-12-02 13:30 +03:30") || !strings.Contains(body.String(), "2026-12-02T10:00:00Z") {
		t.Fatal("portal date or time zone mismatch")
	}
}
