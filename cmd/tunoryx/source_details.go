package main

import (
	"encoding/json"
	"net/http"
	"net/url"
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
		m.applyMetadata(i, data[i.ID])
	}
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
	mux.HandleFunc("GET /api/sources/{id}/edit", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		i := find(r.PathValue("id"))
		if i == nil {
			m.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		v := struct {
			ID, Name, Host, URL string
			Configured          bool
		}{i.ID, i.Name, i.Host, i.link, i.Configured}
		m.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		respond(w, v)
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
		var x struct {
			Name *string
			URL  *string
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&x) != nil || (x.Name == nil && x.URL == nil) || (x.Name != nil && len(strings.TrimSpace(*x.Name)) > 120) {
			http.Error(w, "invalid subscription settings", 400)
			return
		}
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
		if x.URL != nil && strings.TrimSpace(*x.URL) != "" && strings.TrimSpace(*x.URL) != i.link {
			link := strings.TrimSpace(*x.URL)
			if i.Configured {
				http.Error(w, "configured source: edit sources.yaml", 409)
				return
			}
			if !validLink(link) {
				http.Error(w, "https required", 400)
				return
			}
			for _, s := range m.items {
				if s != i && s.link == link {
					http.Error(w, "duplicate", 409)
					return
				}
			}
			u, _ := url.Parse(link)
			i.link = link
			i.Host = u.Host
			i.etag = ""
			i.ids = nil
			i.membership = map[string]bool{}
			i.Import = nil
			i.Added = 0
			i.Unsupported = 0
			i.Duplicates = 0
			i.LastRefresh = time.Time{}
			i.Updated = time.Now()
			i.Message = ""
			i.queued = !i.Disabled
			if !i.Disabled {
				i.State = "queued"
			}
		}
		if x.Name != nil {
			i.Name = strings.TrimSpace(*x.Name)
		}
		if m.saveMetadataLocked() != nil {
			*i = old
			http.Error(w, "save failed", 500)
			return
		}
		m.signal()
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
		if i.Configured {
			http.Error(w, "configured source: disable it or edit sources.yaml", 409)
			return
		}
		if i.State == "fetching" || i.State == "importing" {
			http.Error(w, "source busy", 409)
			return
		}
		old := append([]*source(nil), m.items...)
		for j, s := range m.items {
			if s == i {
				m.items = append(m.items[:j], m.items[j+1:]...)
				break
			}
		}
		if m.saveMetadataLocked() != nil {
			m.items = old
			http.Error(w, "save failed", 500)
			return
		}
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
