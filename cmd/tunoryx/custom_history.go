package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type revisionInfo struct {
	Revision int       `json:"revision"`
	SavedAt  time.Time `json:"savedAt"`
}

func writePrivateJSON(path string, v any) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".settings-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(v)
	if e == nil {
		e = f.Sync()
	}
	e = errors.Join(e, f.Close())
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
func (m *customization) historyDir() string { return m.file + ".history" }
func (m *customization) history() []revisionInfo {
	rows := []revisionInfo{}
	entries, _ := os.ReadDir(m.historyDir())
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		n, e := strconv.Atoi(strings.TrimSuffix(entry.Name(), ".json"))
		if e != nil || n < 1 || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, e := entry.Info()
		if e == nil {
			rows = append(rows, revisionInfo{n, info.ModTime()})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Revision > rows[j].Revision })
	return rows
}
func (m *customization) archive(v *customConfig) error {
	if v == nil {
		return nil
	}
	if e := os.MkdirAll(m.historyDir(), 0700); e != nil {
		return e
	}
	return writePrivateJSON(filepath.Join(m.historyDir(), fmt.Sprintf("%d.json", v.Version)), v)
}
func (m *customization) pruneHistory() {
	rows := m.history()
	if len(rows) > 10 {
		for _, v := range rows[10:] {
			_ = os.Remove(filepath.Join(m.historyDir(), fmt.Sprintf("%d.json", v.Revision)))
		}
	}
}
func (m *customization) historyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/customization/history", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		respond(w, m.history())
	})
	mux.HandleFunc("POST /api/customization/restore", func(w http.ResponseWriter, r *http.Request) {
		var x struct {
			Version, Revision int
			Reset             bool
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&x) != nil {
			http.Error(w, "invalid revision", 400)
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		old := m.current.Load()
		if x.Version != old.Version {
			http.Error(w, "configuration changed; reload", 409)
			return
		}
		v := defaultCustom(m.workers)
		if !x.Reset {
			if x.Revision < 1 || x.Revision >= old.Version {
				http.Error(w, "invalid revision", 400)
				return
			}
			b, e := os.ReadFile(filepath.Join(m.historyDir(), fmt.Sprintf("%d.json", x.Revision)))
			if e != nil {
				http.NotFound(w, r)
				return
			}
			v.PresetsRemoved = false
			if json.Unmarshal(b, &v) != nil {
				http.Error(w, "invalid revision file", 500)
				return
			}
		}
		if !v.PresetsRemoved { removeLegacyPresets(&v) }
		v.Version = old.Version + 1
		if e := m.validate(v); e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		if e := m.apply(v, true); e != nil {
			http.Error(w, e.Error(), 409)
			return
		}
		respond(w, redacted(m.current.Load()))
	})
}
