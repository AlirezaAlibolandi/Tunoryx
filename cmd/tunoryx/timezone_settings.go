package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata"
)

type timezoneValue struct {
	TimeZone string `json:"timeZone"`
}

type timezoneSettings struct {
	path    string
	mu      sync.Mutex
	current atomic.Pointer[time.Location]
}

func validateTimezone(name string) (*time.Location, error) {
	if name == "" || name == "Local" || name == "localtime" || name == "posixrules" || strings.HasPrefix(name, "posix/") || strings.HasPrefix(name, "right/") || len(name) > 128 || strings.Contains(name, "..") || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\\x00") {
		return nil, errors.New("Invalid time zone. Use an IANA name such as Asia/Tehran.")
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, errors.New("Invalid time zone. Use an IANA name such as Asia/Tehran.")
	}
	return loc, nil
}

func newTimezoneSettings(dir string) (*timezoneSettings, error) {
	s := &timezoneSettings{path: filepath.Join(dir, "timezone-settings.json")}
	loc := time.UTC
	b, err := os.ReadFile(s.path)
	if err == nil {
		var v timezoneValue
		if err = json.Unmarshal(b, &v); err != nil {
			return nil, err
		}
		if loc, err = validateTimezone(v.TimeZone); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	s.current.Store(loc)
	return s, nil
}

func (s *timezoneSettings) location() *time.Location {
	if s != nil {
		if loc := s.current.Load(); loc != nil {
			return loc
		}
	}
	return time.UTC
}

func (s *timezoneSettings) set(name string) error {
	loc, err := validateTimezone(name)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(timezoneValue{TimeZone: loc.String()})
	if err != nil {
		return err
	}
	if err = writePrivate(s.path, b); err != nil {
		return err
	}
	s.current.Store(loc)
	return nil
}

func (s *timezoneSettings) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/timezone", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		respond(w, timezoneValue{TimeZone: s.location().String()})
	})
	mux.HandleFunc("PUT /api/settings/timezone", func(w http.ResponseWriter, r *http.Request) {
		var v timezoneValue
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		d.DisallowUnknownFields()
		if d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "Invalid time zone settings.", 400)
			return
		}
		if _, err := validateTimezone(v.TimeZone); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if err := s.set(v.TimeZone); err != nil {
			http.Error(w, "Could not save time zone.", 500)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		respond(w, timezoneValue{TimeZone: s.location().String()})
	})
}

func portalDisplayTime(value time.Time, loc *time.Location) string {
	if value.IsZero() {
		return "—"
	}
	if loc == nil {
		loc = time.UTC
	}
	return value.In(loc).Format("2006-01-02 15:04 -07:00")
}
