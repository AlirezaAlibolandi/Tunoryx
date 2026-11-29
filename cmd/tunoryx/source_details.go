package main

import (
	"encoding/json"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
	"tunoryx/internal/gateway"
)

type sourceMetadata struct {
	Name                           string
	IDs                            []string
	Added, Unsupported, Duplicates int
	Import                         *gateway.ImportReport `json:",omitempty"`
	LastRefresh                    time.Time
	Disabled                       bool
}

func (m *sources) restoreMetadata() {
	b, e := os.ReadFile(m.file + ".metadata")
	if e != nil {
		return
	}
	var data map[string]sourceMetadata
	if json.Unmarshal(b, &data) != nil {
		return
	}
	for _, i := range m.items {
		v := data[i.ID]
		i.Name = v.Name
		i.ids = v.IDs
		i.membership = map[string]bool{}
		for _, id := range i.ids {
			i.membership[id] = true
		}
		i.Added = v.Added
		i.Unsupported = v.Unsupported
		i.Duplicates = v.Duplicates
		i.Import = v.Import
		i.LastRefresh = v.LastRefresh
		i.Disabled = v.Disabled
		if i.Disabled {
			i.State = "disabled"
			i.queued = false
		}
	}
}
func (m *sources) saveMetadataLocked() error {
	data := map[string]sourceMetadata{}
	for _, i := range m.items {
		data[i.ID] = sourceMetadata{Name: i.Name, IDs: i.ids, Added: i.Added, Unsupported: i.Unsupported, Duplicates: i.Duplicates, Import: i.Import, LastRefresh: i.LastRefresh, Disabled: i.Disabled}
	}
	b, e := json.Marshal(data)
	if e != nil {
		return e
	}
	tmp := m.file + ".metadata.tmp"
	if e = os.WriteFile(tmp, b, 0600); e != nil {
		return e
	}
	return os.Rename(tmp, m.file+".metadata")
}
func (m *sources) detailRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxies/{id}/sources", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		type ref struct{ ID, Name, Host string }
		out := []ref{}
		id := r.PathValue("id")
		for _, s := range m.items {
			j := sort.SearchStrings(s.ids, id)
			if j < len(s.ids) && s.ids[j] == id {
				out = append(out, ref{s.ID, s.Name, s.Host})
			}
		}
		respond(w, out)
	})
	find := func(id string) *source {
		for _, i := range m.items {
			if i.ID == id {
				return i
			}
		}
		return nil
	}
	mux.HandleFunc("GET /api/sources/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		i := find(r.PathValue("id"))
		if i == nil {
			m.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		v := *i
		m.mu.Unlock()
		respond(w, struct {
			source
			Progress gateway.Progress
		}{v, m.pool.Progress(v.ids)})
	})
	mux.HandleFunc("GET /api/sources/{id}/proxies", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		i := find(r.PathValue("id"))
		if i == nil {
			m.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		ids := append([]string{}, i.ids...)
		m.mu.Unlock()
		proxyPage(w, r, m.pool, ids)
	})
	mux.HandleFunc("PATCH /api/sources/{id}", func(w http.ResponseWriter, r *http.Request) {
		var x struct{ Name string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&x) != nil || len(x.Name) > 120 {
			http.Error(w, "invalid name", 400)
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		i := find(r.PathValue("id"))
		if i == nil {
			http.NotFound(w, r)
			return
		}
		old := i.Name
		i.Name = strings.TrimSpace(x.Name)
		if m.saveMetadataLocked() != nil {
			i.Name = old
			http.Error(w, "save failed", 500)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /api/sources/{id}/toggle", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		i := find(r.PathValue("id"))
		if i == nil {
			http.NotFound(w, r)
			return
		}
		if i.State == "fetching" || i.State == "importing" {
			http.Error(w, "source busy", 409)
			return
		}
		old := *i
		i.Disabled = !i.Disabled
		if i.Disabled {
			i.queued = false
			i.State = "disabled"
		} else {
			i.queued = true
			i.State = "queued"
		}
		if m.saveMetadataLocked() != nil {
			*i = old
			http.Error(w, "save failed", 500)
			return
		}
		m.signal()
		w.WriteHeader(204)
	})
	mux.HandleFunc("DELETE /api/sources/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		i := find(r.PathValue("id"))
		if i == nil {
			http.NotFound(w, r)
			return
		}
		if i.seeded {
			http.Error(w, "configured source: disable it or edit sources.yaml", 409)
			return
		}
		if i.State == "fetching" || i.State == "importing" {
			http.Error(w, "source busy", 409)
			return
		}
		urls := []string{}
		for _, s := range m.items {
			if s != i && !s.seeded {
				urls = append(urls, s.link)
			}
		}
		b, _ := json.Marshal(urls)
		tmp := m.file + ".tmp"
		if e := os.WriteFile(tmp, b, 0600); e != nil {
			http.Error(w, "save failed", 500)
			return
		}
		if e := os.Rename(tmp, m.file); e != nil {
			http.Error(w, "save failed", 500)
			return
		}
		for j, s := range m.items {
			if s == i {
				m.items = append(m.items[:j], m.items[j+1:]...)
				break
			}
		}
		m.saveMetadataLocked()
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /api/sources/{id}/refresh", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		i := find(r.PathValue("id"))
		if i == nil {
			http.NotFound(w, r)
			return
		}
		if i.Disabled {
			http.Error(w, "source disabled", 409)
			return
		}
		i.queued = true
		if i.State != "fetching" && i.State != "importing" {
			i.State = "queued"
		}
		m.signal()
		w.WriteHeader(202)
	})
}
