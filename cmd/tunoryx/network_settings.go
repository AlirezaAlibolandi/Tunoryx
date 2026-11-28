package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
)

type networkSettings struct {
	ProxyHost     string `json:"proxyHost"`
	ProxyPort     int    `json:"proxyPort"`
	DashboardHost string `json:"dashboardHost"`
	DashboardPort int    `json:"dashboardPort"`
}

func (v *networkSettings) validate() error {
	var err error
	if v.ProxyHost == "" || v.DashboardHost == "" {
		return errors.New("Bind addresses are required.")
	}
	if v.ProxyHost, err = bindIP(v.ProxyHost); err != nil {
		return err
	}
	if v.DashboardHost, err = bindIP(v.DashboardHost); err != nil {
		return err
	}
	if v.ProxyPort < 1 || v.ProxyPort > 65535 || v.DashboardPort < 1 || v.DashboardPort > 65535 || v.ProxyPort == v.DashboardPort {
		return errors.New("Service ports must be distinct and between 1 and 65535.")
	}
	return nil
}

func networkFile(dir string) string { return filepath.Join(dir, "network-settings.json") }
func readNetwork(dir string) (*networkSettings, error) {
	b, err := os.ReadFile(networkFile(dir))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v networkSettings
	if err = json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	if err = v.validate(); err != nil {
		return nil, err
	}
	return &v, nil
}
func networkFromConfig(c config) networkSettings {
	return networkSettings{c.MixedHost, c.Mixed, c.AdminHost, c.Admin}
}
func (v networkSettings) apply(c *config) {
	c.MixedHost, c.Mixed, c.AdminHost, c.Admin = v.ProxyHost, v.ProxyPort, v.DashboardHost, v.DashboardPort
}
func checkNetworkChange(v, active networkSettings, listeners []customListener) error {
	for _, l := range listeners {
		if l.Port == v.ProxyPort || l.Port == v.DashboardPort {
			return fmt.Errorf("Port %d conflicts with a custom listener.", l.Port)
		}
	}
	for _, s := range []struct {
		host string
		port int
	}{{v.ProxyHost, v.ProxyPort}, {v.DashboardHost, v.DashboardPort}} {
		port := s.port
		if port == active.ProxyPort || port == active.DashboardPort {
			port = 0
		}
		ln, err := net.Listen(bindNetwork(s.host), bindEndpoint(s.host, port))
		if err != nil {
			return fmt.Errorf("Cannot bind %s: %w", bindEndpoint(s.host, s.port), err)
		}
		ln.Close()
	}
	return nil
}
func (m *customization) networkRoutes(mux *http.ServeMux, dir string, active networkSettings, overridden, dashboardPortManaged, dashboardHostManaged bool) {
	snapshot := func(r *http.Request) any {
		desired := active
		if m.pendingNetwork != nil {
			desired = *m.pendingNetwork
		}
		if dashboardPortManaged {
			desired.DashboardPort = active.DashboardPort
		}
		if dashboardHostManaged {
			desired.DashboardHost = active.DashboardHost
		}
		ips, preferred := interfaceIPs(), requestIP(r)
		return map[string]any{"active": active, "configured": desired, "restartRequired": active != desired, "startupOverride": overridden, "dashboardPortManagedByEnv": dashboardPortManaged, "dashboardHostManagedByEnv": dashboardHostManaged,
			"interfaceHosts": interfaceHosts(ips, preferred), "proxyEndpoints": advertisedEndpoints(bindEndpoint(active.ProxyHost, active.ProxyPort), ips, preferred),
			"dashboardEndpoints": advertisedEndpoints(bindEndpoint(active.DashboardHost, active.DashboardPort), ips, preferred)}
	}
	mux.HandleFunc("GET /api/settings/network", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		respond(w, snapshot(r))
	})
	mux.HandleFunc("PUT /api/settings/network", func(w http.ResponseWriter, r *http.Request) {
		var v networkSettings
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		d.DisallowUnknownFields()
		if d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "Invalid network settings.", 400)
			return
		}
		if dashboardPortManaged && v.DashboardPort != active.DashboardPort {
			http.Error(w, "Dashboard port is managed by DASHBOARD_PORT.", 409)
			return
		}
		if err := v.validate(); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if dashboardHostManaged && v.DashboardHost != active.DashboardHost {
			http.Error(w, "Dashboard host is managed by DASHBOARD_HOST.", 409)
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if err := checkNetworkChange(v, active, m.current.Load().Listeners); err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		if err := writePrivateJSON(networkFile(dir), v); err != nil {
			http.Error(w, "Could not save network settings.", 500)
			return
		}
		m.pendingNetwork = &v
		respond(w, snapshot(r))
	})
}
