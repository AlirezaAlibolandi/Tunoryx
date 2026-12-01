package main

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"tunoryx/internal/gateway"
)

func (m *customization) routingPreview(w http.ResponseWriter, r *http.Request) {
	var x struct {
		Version  int          `json:"version"`
		Rules    []customRule `json:"rules"`
		Target   string       `json:"target"`
		Client   string       `json:"client"`
		Listener string       `json:"listener"`
		Username string       `json:"username"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&x) != nil || !gateway.ValidTarget(x.Target) {
		http.Error(w, "target must be host:port", 400)
		return
	}
	x.Client = strings.TrimSpace(x.Client)
	if x.Client != "" && clientIP(x.Client) != x.Client {
		http.Error(w, "invalid client address", 400)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v := *m.current.Load()
	if x.Version != v.Version {
		http.Error(w, "configuration changed; reload", 409)
		return
	}
	if x.Rules != nil {
		v.Rules = x.Rules
	}
	if e := m.validate(v); e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	if x.Listener == "" {
		x.Listener = "primary"
	}
	profile := ""
	if x.Listener != "primary" {
		found := false
		for _, l := range v.Listeners {
			if l.ID == x.Listener && l.Enabled {
				profile = l.Profile
				found = true
				break
			}
		}
		if !found {
			http.Error(w, "listener unavailable", 400)
			return
		}
	}
	if profile == "" && x.Client != "" && m.clients != nil {
		m.clients.mu.Lock()
		if c := m.clients.disk.Clients[x.Client]; c != nil {
			p, _ := m.clients.effective(c)
			profile = p.Profile
		}
		m.clients.mu.Unlock()
	}
	peer := ""
	if x.Client != "" {
		peer = net.JoinHostPort(x.Client, "0")
	}
	p, rule, e := m.decision(&v, x.Listener, profile, x.Username, x.Target, peer)
	action := "proxy"
	if e != nil {
		action = "reject"
	} else if p.Direct {
		action = "direct"
	} else if p.Mode == gateway.RoutingIntelligent {
		action = "intelligent"
	}
	explicit := profile != "" || rule != ""
	if x.Listener != "primary" {
		for _, u := range v.Users {
			if u.Username == x.Username && activeUser(u) && u.Profile != "" {
				explicit = true
				break
			}
		}
	}
	if !explicit && m.clients != nil && x.Client != "" && p.Mode != gateway.RoutingUnique {
		m.clients.mu.Lock()
		personal := m.clients.disk.Routes[routeKey(x.Listener, x.Username, peer)]
		m.clients.mu.Unlock()
		if mode := gateway.PersonalRoutingMode(personal); mode != "" {
			p.Mode = mode
			if mode == gateway.RoutingIntelligent {
				action = "intelligent"
			} else {
				action = "proxy"
			}
		}
	}
	respond(w, map[string]any{"action": action, "rule": rule, "mode": p.Mode, "service": gateway.ServiceFamily(x.Target)})
}
