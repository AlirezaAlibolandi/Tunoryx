package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"tunoryx/internal/gateway"
)

type routingSettings struct {
	mu   sync.Mutex
	file string
	pool *gateway.Pool
}
type routingData struct {
	Mode string `json:"mode"`
}

func newRoutingSettings(dir string, p *gateway.Pool) (*routingSettings, error) {
	s := &routingSettings{file: filepath.Join(dir, "routing-settings.json"), pool: p}
	d := routingData{Mode: gateway.RoutingBalanced}
	b, e := os.ReadFile(s.file)
	if e == nil {
		if json.Unmarshal(b, &d) != nil {
			return nil, errors.New("invalid routing settings")
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	if !p.SetRoutingMode(d.Mode) {
		return nil, errors.New("invalid routing mode")
	}
	return s, nil
}
func (s *routingSettings) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/routing", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(routingData{s.pool.RoutingMode()})
	})
	mux.HandleFunc("PATCH /api/settings/routing", func(w http.ResponseWriter, r *http.Request) {
		var d routingData
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if dec.Decode(&d) != nil || dec.Decode(new(any)) != io.EOF || !gateway.ValidRoutingMode(d.Mode) {
			http.Error(w, "invalid routing mode", 400)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := s.save(d); err != nil {
			http.Error(w, "could not persist routing settings", 500)
			return
		}
		s.pool.SetRoutingMode(d.Mode)
		w.WriteHeader(204)
	})
}
func (s *routingSettings) save(d routingData) error {
	f, e := os.CreateTemp(filepath.Dir(s.file), ".routing-settings-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(d)
	if e == nil {
		e = f.Sync()
	}
	e = errors.Join(e, f.Close())
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), s.file)
}
