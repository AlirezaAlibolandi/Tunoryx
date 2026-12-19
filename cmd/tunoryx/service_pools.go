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

type servicePoolController struct {
	pool *gateway.Pool
	path string
	mu   sync.Mutex
}

func newServicePoolController(dir string, pool *gateway.Pool) (*servicePoolController, error) {
	c := &servicePoolController{pool: pool, path: filepath.Join(dir, "service-pools.json")}
	cfg := gateway.DefaultServicePoolSettings()
	if raw, err := os.ReadFile(c.path); err == nil {
		if json.Unmarshal(raw, &cfg) != nil {
			return nil, errors.New("invalid service pool settings")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if !pool.SetServicePoolSettings(cfg) {
		return nil, errors.New("invalid service pool settings")
	}
	return c, nil
}

func (c *servicePoolController) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/service-pools", func(w http.ResponseWriter, r *http.Request) {
		respond(w, map[string]any{"settings": c.pool.ServicePoolSettings(), "services": c.pool.ServicePoolSummaries()})
	})
	mux.HandleFunc("PUT /api/service-pools/settings", func(w http.ResponseWriter, r *http.Request) {
		var cfg gateway.ServicePoolSettings
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		dec.DisallowUnknownFields()
		if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF || !cfg.Valid() {
			http.Error(w, "Invalid service pool settings", http.StatusBadRequest)
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if err := writePrivateJSON(c.path, cfg); err != nil {
			http.Error(w, "Could not save service pool settings", http.StatusInternalServerError)
			return
		}
		c.pool.SetServicePoolSettings(cfg)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/service-pools/{family}", func(w http.ResponseWriter, r *http.Request) {
		offset, limit := pagination(r)
		rows, total, ok := c.pool.ServicePoolRows(r.PathValue("family"), offset, limit)
		if !ok {
			http.NotFound(w, r)
			return
		}
		respond(w, map[string]any{"items": rows, "total": total, "offset": offset, "limit": limit})
	})
	mux.HandleFunc("POST /api/service-pools/{family}/retest", func(w http.ResponseWriter, r *http.Request) {
		if !c.pool.RetestService(r.PathValue("family"), r.URL.Query().Get("id")) {
			http.Error(w, "Service or subscription configuration unavailable", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
}
