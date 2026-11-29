package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
)

type adminRouteTarget struct {
	Key, Label, Route string
}

func (m *customization) routeTargets(ip string) []adminRouteTarget {
	targets := []adminRouteTarget{}
	add := func(id, name, user string) {
		identity := user
		if identity == "" {
			identity = ip
		}
		key := routeKey(id, user, ip)
		targets = append(targets, adminRouteTarget{key, identity + " · " + name, m.clients.disk.Routes[key]})
	}
	m.clients.mu.Lock()
	defer m.clients.mu.Unlock()
	if ip != "" && m.clients.disk.Clients[ip] == nil {
		return targets
	}
	primary := m.auth.snapshot()
	if primary.Enabled && ip == "" {
		add("primary", "ورودی اصلی", primary.Username)
	} else if !primary.Enabled && ip != "" {
		add("primary", "ورودی اصلی", "")
	}
	v := m.current.Load()
	for _, l := range v.Listeners {
		if !l.Enabled {
			continue
		}
		if !l.Auth && ip != "" {
			add(l.ID, l.Name, "")
		}
		if l.Auth && ip == "" {
			for _, u := range v.Users {
				if activeUser(u) && slices.Contains(l.Users, u.Username) {
					add(l.ID, l.Name, u.Username)
				}
			}
		}
	}
	return targets
}

func (m *customization) adminPersonalRoute(w http.ResponseWriter, r *http.Request) {
	ip := r.URL.Query().Get("ip")
	if ip != "" && clientIP(ip) != ip {
		http.Error(w, "invalid client address", http.StatusBadRequest)
		return
	}
	targets := m.routeTargets(ip)
	groups, options := m.routeCatalog()
	if r.Method == http.MethodGet {
		respond(w, map[string]any{"targets": targets, "groups": groups})
		return
	}
	var input struct {
		Key   string
		Route *string
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	dec.DisallowUnknownFields()
	if dec.Decode(&input) != nil || !errors.Is(dec.Decode(new(any)), io.EOF) || input.Route == nil || !validPortalRoute(*input.Route, options) {
		http.Error(w, "انتخاب معتبر نیست؛ فهرست مسیرها را دوباره باز کنید.", http.StatusBadRequest)
		return
	}
	for _, target := range targets {
		if target.Key == input.Key {
			if err := m.clients.saveRoute(target.Key, *input.Route); err != nil {
				http.Error(w, "ذخیرهٔ مسیر انجام نشد.", http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	http.Error(w, "کاربر یا ورودی در دسترس نیست.", http.StatusBadRequest)
}
