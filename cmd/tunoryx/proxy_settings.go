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
	"tunoryx/internal/gateway"
)

type proxySettings struct {
	mu     sync.RWMutex
	file   string
	policy gateway.ProxyAuth
}

type proxySettingsData struct {
	Enabled  bool   `json:"enabled"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func validProxyCredentials(username, password string) bool {
	if len(username) == 0 || len(username) > 222 || len(password) == 0 || len(password) > 255 || strings.ContainsAny(password, "\r\n\x00") {
		return false
	}
	for _, c := range username {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

func newProxySettings(dir, password string) (*proxySettings, error) {
	s := &proxySettings{file: filepath.Join(dir, "proxy-settings.json"), policy: gateway.ProxyAuth{Enabled: true, Username: "tunoryx", Password: password}}
	b, err := os.ReadFile(s.file)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var d struct {
		Enabled  *bool  `json:"enabled"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if json.Unmarshal(b, &d) != nil || d.Enabled == nil || !validProxyCredentials(d.Username, d.Password) {
		return nil, errors.New("invalid proxy settings file")
	}
	s.policy = gateway.ProxyAuth{Enabled: *d.Enabled, Username: d.Username, Password: d.Password}
	return s, nil
}

func (s *proxySettings) snapshot() gateway.ProxyAuth {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.policy
}

func (s *proxySettings) save(p gateway.ProxyAuth) error {
	b, err := json.Marshal(proxySettingsData{p.Enabled, p.Username, p.Password})
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.file), ".proxy-settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), s.file)
}

func (s *proxySettings) routes(mux *http.ServeMux, host string, port int, dashboard string) {
	mux.HandleFunc("GET /api/settings/proxy", func(w http.ResponseWriter, r *http.Request) {
		p := s.snapshot()
		ips, preferred := interfaceIPs(), requestIP(r)
		clients := advertisedEndpoints(bindEndpoint(host, port), ips, preferred)
		dashboards := advertisedEndpoints(dashboard, ips, preferred)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"enabled": p.Enabled, "username": p.Username, "password_set": p.Password != "", "host": host, "port": port, "address": bindEndpoint(host, port), "client_address": firstEndpoint(clients), "client_addresses": clients, "dashboard_address": dashboard, "dashboard_client_addresses": dashboards})
	})
	mux.HandleFunc("PATCH /api/settings/proxy", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Enabled  *bool   `json:"enabled"`
			Username *string `json:"username"`
			Password *string `json:"password"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || input.Enabled == nil && input.Username == nil && input.Password == nil {
			http.Error(w, "invalid proxy settings", 400)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		p := s.policy
		if input.Enabled != nil {
			p.Enabled = *input.Enabled
		}
		if input.Username != nil {
			p.Username = *input.Username
		}
		if input.Password != nil && *input.Password != "" {
			p.Password = *input.Password
		}
		if !validProxyCredentials(p.Username, p.Password) {
			http.Error(w, "invalid proxy credentials: username must be 1-222 ASCII letters, digits, dots, underscores or hyphens; password must be 1-255 bytes", 400)
			return
		}
		if err := s.save(p); err != nil {
			http.Error(w, "could not persist proxy settings", 500)
			return
		}
		s.policy = p
		w.WriteHeader(204)
	})
}
