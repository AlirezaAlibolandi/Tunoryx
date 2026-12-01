package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

func (c *customization) clientLifecycleRoutes(mux *http.ServeMux) {
	m := c.clients
	mux.HandleFunc("POST /api/clients/{ip}/archive", func(w http.ResponseWriter, r *http.Request) {
		var x struct {
			Archived *bool `json:"archived"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&x) != nil || x.Archived == nil {
			http.Error(w, "invalid archive request", 400)
			return
		}
		ip := clientIP(r.PathValue("ip"))
		m.flushMu.Lock()
		defer m.flushMu.Unlock()
		m.mu.Lock()
		defer m.mu.Unlock()
		v := m.disk.Clients[ip]
		if v == nil {
			http.NotFound(w, r)
			return
		}
		old, rev := v.Archived, m.revision
		v.Archived = *x.Archived
		m.revision++
		if e := m.persistLocked(); e != nil {
			v.Archived = old
			m.revision = rev
			http.Error(w, "client settings save failed", 500)
			return
		}
		if v.Archived {
			m.disconnectLocked(ip)
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("DELETE /api/clients/{ip}", func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r.PathValue("ip"))
		m.flushMu.Lock()
		defer m.flushMu.Unlock()
		m.mu.Lock()
		defer m.mu.Unlock()
		v := m.disk.Clients[ip]
		if v == nil {
			http.NotFound(w, r)
			return
		}
		if rt := m.runtime[ip]; rt != nil && len(rt.sessions) > 0 {
			http.Error(w, "disconnect client before deletion", 409)
			return
		}
		oldRoutes := map[string]string{}
		for k, value := range m.disk.Routes {
			if strings.HasSuffix(k, "/ip/"+ip) {
				oldRoutes[k] = value
				delete(m.disk.Routes, k)
			}
		}
		rev := m.revision
		delete(m.disk.Clients, ip)
		if r.URL.Query().Get("block") == "1" {
			now := time.Now().UTC()
			stub := &clientRecord{IP: ip, Policy: clientPolicy{Blocked: true}, FirstSeen: now, LastSeen: now}
			m.initRecord(stub)
			m.disk.Clients[ip] = stub
		}
		m.revision++
		if e := m.persistLocked(); e != nil {
			m.disk.Clients[ip] = v
			for k, value := range oldRoutes {
				m.disk.Routes[k] = value
			}
			m.revision = rev
			http.Error(w, "client deletion save failed", 500)
			return
		}
		delete(m.runtime, ip)
		w.WriteHeader(204)
	})
}
