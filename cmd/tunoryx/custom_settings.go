package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"tunoryx/internal/gateway"
)

type customProfile struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Policy gateway.Policy `json:"policy"`
}
type customListener struct {
	BandwidthMbps  float64  `json:"bandwidthMbps"`
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Host           string   `json:"host"`
	Port           int      `json:"port"`
	Protocol       string   `json:"protocol"`
	Profile        string   `json:"profile"`
	Enabled        bool     `json:"enabled"`
	Auth           bool     `json:"auth"`
	Users          []string `json:"users"`
	MaxConnections int      `json:"maxConnections"`
}
type customUser struct {
	QuotaMiB       int64   `json:"quotaMiB"`
	BandwidthMbps  float64 `json:"bandwidthMbps"`
	Username       string  `json:"username"`
	Password       string  `json:"password,omitempty"`
	HasPassword    bool    `json:"hasPassword,omitempty"`
	Enabled        bool    `json:"enabled"`
	Profile        string  `json:"profile"`
	MaxConnections int     `json:"maxConnections"`
	Expires        string  `json:"expires"`
}
type customRule struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Value    string `json:"value"`
	Profile  string `json:"profile"`
	Listener string `json:"listener"`
	Enabled  bool   `json:"enabled"`
}
type sourcePolicy struct {
	MaxLatencyMS    int      `json:"maxLatencyMS"`
	MinMbps         float64  `json:"minMbps"`
	MinSuccess      float64  `json:"minSuccess"`
	Tags            []string `json:"tags"`
	UserAgent       string   `json:"userAgent"`
	AutoRefresh     bool     `json:"autoRefresh"`
	IntervalMinutes int      `json:"intervalMinutes"`
	Priority        int      `json:"priority"`
	MaxConfigs      int      `json:"maxConfigs"`
	Protocols       []string `json:"protocols"`
}

func defaultSourcePolicy() sourcePolicy { return sourcePolicy{AutoRefresh: true, IntervalMinutes: 60} }

type customConfig struct {
	PresetsRemoved bool                     `json:"presetsRemoved"`
	Version        int                      `json:"version"`
	Profiles       []customProfile          `json:"profiles"`
	Listeners      []customListener         `json:"listeners"`
	Users          []customUser             `json:"users"`
	Rules          []customRule             `json:"rules"`
	Health         gateway.HealthSettings   `json:"health"`
	Resources      gateway.ResourceSettings `json:"resources"`
	Sources        map[string]sourcePolicy  `json:"sources"`
}
type managedListener struct {
	listener net.Listener
	cancel   context.CancelFunc
	done     chan struct{}
}
type customization struct {
	timezone                *timezoneSettings
	traffic                 *trafficMeter
	clients                 *clientManager
	mu                      sync.Mutex
	current                 atomic.Pointer[customConfig]
	file                    string
	ctx                     context.Context
	pool                    *gateway.Pool
	sources                 *sources
	auth                    *proxySettings
	primary, admin, workers int
	primaryHost             string
	pendingNetwork          *networkSettings
	running                 map[string]*managedListener
	activeMu                sync.Mutex
	active                  map[string]int
	diagnostics             chan struct{}
}

func defaultCustom(workers int) customConfig {
	v := customConfig{Version: 1, Health: gateway.DefaultHealth(), Resources: gateway.DefaultResources(workers), Sources: map[string]sourcePolicy{}, Listeners: []customListener{}, Users: []customUser{}, Rules: []customRule{}}
	v.Profiles = []customProfile{}
	v.PresetsRemoved = true
	return v
}

func removeLegacyPresets(v *customConfig) map[string]bool {
	removed := map[string]bool{}
	legacy := map[string]customProfile{}
	for _, x := range []struct{ id, name, mode string }{{"balanced", "Browsing", gateway.RoutingBalanced}, {"telegram", "Telegram", gateway.RoutingSticky}, {"crawler", "Crawler", gateway.RoutingUnique}, {"fast", "High speed", gateway.RoutingFastest}, {"rotation", "Rotation", gateway.RoutingRotate}} {
		p := gateway.DefaultPolicy()
		p.Mode = x.mode
		if x.mode == gateway.RoutingUnique {
			p.MaxPerIP = 1
		}
		if x.mode == gateway.RoutingSticky {
			p.IdleSeconds = 1800
		}
		legacy[x.id] = customProfile{x.id, x.name, p}
		removed[x.id] = true
	}
	v.Profiles = slices.DeleteFunc(v.Profiles, func(p customProfile) bool {
		expected, exists := legacy[p.ID]
		if exists && reflect.DeepEqual(p, expected) {
			return true
		}
		delete(removed, p.ID)
		return false
	})
	for i, user := range v.Users {
		if removed[user.Profile] {
			v.Users[i].Profile = ""
		}
	}
	for i, listener := range v.Listeners {
		if removed[listener.Profile] {
			v.Listeners[i].Profile = ""
		}
	}
	for i, rule := range v.Rules {
		if removed[rule.Profile] {
			v.Rules[i].Profile = ""
		}
	}
	v.PresetsRemoved = true
	return removed
}
func (v customConfig) profile(id string) (gateway.Policy, bool) {
	for _, p := range v.Profiles {
		if p.ID == id {
			return p.Policy, true
		}
	}
	return gateway.Policy{}, false
}
func validID(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-", c) {
			return false
		}
	}
	return true
}
func (m *customization) validate(v customConfig) error {
	if len(v.Profiles) > 64 || len(v.Listeners) > 32 || len(v.Users) > 128 || len(v.Rules) > 256 || len(v.Sources) > 1024 {
		return errors.New("configuration capacity exceeded")
	}
	h, r := v.Health, v.Resources
	if h.IntervalSeconds < 30 || h.IntervalSeconds > 3600 || h.TimeoutSeconds < 2 || h.TimeoutSeconds > 60 || h.DialSeconds < 2 || h.DialSeconds > 25 || h.Attempts < 1 || h.Attempts > 10 || h.MaxBackoffSeconds < 60 || h.MaxBackoffSeconds > 86400 || h.MaximumLatencyMS < 0 || h.MaximumLatencyMS > 60000 || h.PassiveThreshold < 1 || h.PassiveThreshold > 10 || (h.ProbeURL != "" && !gateway.ValidProbeURL(h.ProbeURL)) {
		return errors.New("invalid health limits")
	}
	if r.DailyTestMiB < 0 || r.DailyTestMiB > 1048576 || !slices.Contains([]string{"auto", "eco", "turbo", "manual", "idle"}, r.Mode) || r.Workers < 1 || r.Workers > 128 || r.BudgetPercent < 1 || r.BudgetPercent > 80 || r.CapacityMbps < 0 || r.CapacityMbps > 10000 || r.CacheCapacity < 16 || r.CacheCapacity > 512 || r.CPUPercent < 5 || r.CPUPercent > 100 {
		return errors.New("invalid resource limits")
	}
	profiles := map[string]bool{"": true}
	for _, p := range v.Profiles {
		if !validID(p.ID) || p.ID == "reject" || profiles[p.ID] || strings.TrimSpace(p.Name) == "" || len(p.Name) > 120 {
			return errors.New("invalid or duplicate profile")
		}
		if e := p.Policy.Validate(); e != nil {
			return fmt.Errorf("profile %s: %w", p.ID, e)
		}
		profiles[p.ID] = true
	}
	users := map[string]bool{}
	for _, u := range v.Users {
		if !validID(u.Username) || u.Username == "tunoryx" || users[u.Username] || !validProxyCredentials(u.Username, u.Password) || !profiles[u.Profile] || u.MaxConnections < 1 || u.MaxConnections > 1024 || u.QuotaMiB < 0 || u.QuotaMiB > 1000000000 || u.BandwidthMbps < 0 || u.BandwidthMbps > 10000 || (u.BandwidthMbps > 0 && u.BandwidthMbps < 0.1) {
			return errors.New("invalid or duplicate user")
		}
		if u.Expires != "" {
			if _, e := time.Parse(time.RFC3339, u.Expires); e != nil {
				return errors.New("invalid user expiry")
			}
		}
		users[u.Username] = true
	}
	ids := map[string]bool{"primary": true}
	ports := map[int]bool{m.primary: true, m.admin: true}
	if m.pendingNetwork != nil {
		ports[m.pendingNetwork.ProxyPort] = true
		ports[m.pendingNetwork.DashboardPort] = true
	}
	for _, l := range v.Listeners {
		ip, e := netip.ParseAddr(l.Host)
		if !validID(l.ID) || ids[l.ID] || strings.TrimSpace(l.Name) == "" || len(l.Name) > 120 || e != nil || !ip.Is4() || (!ip.IsLoopback() && !ip.IsPrivate() && !ip.IsUnspecified()) || l.Port < 1024 || l.Port > 65535 || ports[l.Port] || !slices.Contains([]string{"mixed", "http", "socks5"}, l.Protocol) || !profiles[l.Profile] || l.MaxConnections < 1 || l.MaxConnections > 1024 || l.BandwidthMbps < 0 || l.BandwidthMbps > 10000 || (l.BandwidthMbps > 0 && l.BandwidthMbps < 0.1) {
			return errors.New("invalid listener (port, bind, authentication or profile)")
		}
		if l.Auth && len(l.Users) == 0 {
			return errors.New("authenticated listener requires users")
		}
		for _, u := range l.Users {
			if !users[u] {
				return errors.New("unknown listener user")
			}
		}
		ids[l.ID] = true
		ports[l.Port] = true
	}
	for _, r := range v.Rules {
		if len(r.Name) > 120 || r.Name == "" || len(r.Value) > 253 || (!profiles[r.Profile] && r.Profile != "reject" && r.Profile != "@direct" && r.Profile != "@proxy" && r.Profile != "@intelligent") || (r.Listener != "" && !ids[r.Listener]) {
			return errors.New("invalid routing rule")
		}
		switch r.Type {
		case "domain", "suffix", "keyword", "username":
			if r.Value == "" {
				return errors.New("rule value required")
			}
		case "service":
			if !gateway.KnownServiceFamily(r.Value) {
				return errors.New("unknown service family")
			}
		case "cidr", "client-cidr":
			if _, e := netip.ParsePrefix(r.Value); e != nil {
				return errors.New("invalid rule CIDR")
			}
		case "port":
			p, e := strconv.Atoi(r.Value)
			if e != nil || p < 1 || p > 65535 {
				return errors.New("invalid rule port")
			}
		case "all":
		default:
			return errors.New("unknown rule type")
		}
	}
	for _, s := range v.Sources {
		if s.IntervalMinutes < 1 || s.IntervalMinutes > 10080 || s.Priority < 0 || s.Priority > 100 || s.MaxConfigs < 0 || s.MaxConfigs > 100000 || s.MaxLatencyMS < 0 || s.MaxLatencyMS > 60000 || s.MinMbps < 0 || s.MinMbps > 10000 || s.MinSuccess < 0 || s.MinSuccess > 100 || len(s.UserAgent) > 256 || strings.ContainsAny(s.UserAgent, "\r\n\x00") || len(s.Tags) > 32 {
			return errors.New("invalid subscription policy")
		}
	}
	return nil
}
func (m *customization) save(v customConfig) error {
	f, e := os.CreateTemp(filepath.Dir(m.file), ".custom-*")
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
	return os.Rename(f.Name(), m.file)
}
func newCustomization(ctx context.Context, dir string, p *gateway.Pool, s *sources, a *proxySettings, primaryHost string, primary, admin, workers int) (*customization, error) {
	m := &customization{file: filepath.Join(dir, "custom-settings.json"), ctx: ctx, pool: p, sources: s, auth: a, primaryHost: primaryHost, primary: primary, admin: admin, workers: workers, running: map[string]*managedListener{}, active: map[string]int{}, diagnostics: make(chan struct{}, 1)}
	tz, e := newTimezoneSettings(dir)
	if e != nil {
		return nil, e
	}
	m.timezone = tz
	traffic, e := newTrafficMeter(dir)
	if e != nil {
		return nil, e
	}
	m.traffic = traffic
	m.clients, e = newClientManager(dir)
	if e != nil {
		return nil, e
	}
	m.clients.timezone = tz
	v := defaultCustom(workers)
	v.PresetsRemoved = false
	b, e := os.ReadFile(m.file)
	if e == nil {
		if e = json.Unmarshal(b, &v); e != nil {
			return nil, e
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	if !v.PresetsRemoved {
		removed := removeLegacyPresets(&v)
		if e = m.validate(v); e != nil {
			return nil, e
		}
		for _, record := range m.clients.disk.Clients {
			if removed[record.Policy.Profile] {
				record.Policy.Profile = ""
				m.clients.revision++
			}
		}
		for i, group := range m.clients.disk.Groups {
			if removed[group.Profile] {
				m.clients.disk.Groups[i].Profile = ""
				m.clients.revision++
			}
		}
		if e = m.clients.flush(); e != nil {
			return nil, e
		}
		if e = m.save(v); e != nil {
			return nil, e
		}
	}
	if e = m.validate(v); e != nil {
		return nil, e
	}
	if e = m.apply(v, false); e != nil {
		return nil, e
	}
	go m.traffic.run(ctx)
	go m.clients.run(ctx)
	return m, nil
}
func listenerAddr(l customListener) string { return net.JoinHostPort(l.Host, strconv.Itoa(l.Port)) }
func (m *customization) apply(v customConfig, persist bool) error {
	if v.Profiles == nil {
		v.Profiles = []customProfile{}
	}
	if v.Listeners == nil {
		v.Listeners = []customListener{}
	}
	if v.Users == nil {
		v.Users = []customUser{}
	}
	if v.Rules == nil {
		v.Rules = []customRule{}
	}
	if v.Sources == nil {
		v.Sources = map[string]sourcePolicy{}
	}
	next := map[string]*managedListener{}
	created := map[string]*managedListener{}
	defer func() {
		for _, l := range created {
			l.listener.Close()
		}
	}()
	for _, l := range v.Listeners {
		if !l.Enabled {
			continue
		}
		addr := listenerAddr(l)
		if old := m.running[addr]; old != nil {
			next[addr] = old
			continue
		}
		ln, e := net.Listen("tcp", addr)
		if e != nil {
			return fmt.Errorf("listener %s: %w", l.Name, e)
		}
		item := &managedListener{listener: ln, done: make(chan struct{})}
		next[addr] = item
		created[addr] = item
	}
	if persist {
		if e := m.archive(m.current.Load()); e != nil {
			return e
		}
		if e := m.save(v); e != nil {
			return e
		}
	}
	m.current.Store(&v)
	m.pool.Configure(v.Health, v.Resources)
	for addr, l := range m.running {
		if next[addr] == nil {
			l.cancel()
			l.listener.Close()
		}
	}
	for addr, l := range created {
		ctx, cancel := context.WithCancel(m.ctx)
		l.cancel = cancel
		address := addr
		go func() {
			defer close(l.done)
			_ = (gateway.Server{Dynamic: func() gateway.Server { return m.server(address) }}).Serve(ctx, l.listener)
		}()
	}
	m.running = next
	if persist {
		m.pruneHistory()
	}
	clear(created)
	return nil
}
func (m *customization) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.running {
		l.cancel()
		l.listener.Close()
	}
	for _, l := range m.running {
		<-l.done
	}
	if m.clients != nil {
		if e := m.clients.flush(); e != nil {
			log.Printf("client statistics save failed: %v", e)
		}
	}
	if m.traffic != nil {
		_ = m.traffic.flush()
	}
}
func activeUser(u customUser) bool {
	if !u.Enabled {
		return false
	}
	if u.Expires == "" {
		return true
	}
	t, e := time.Parse(time.RFC3339, u.Expires)
	return e == nil && t.After(time.Now())
}
func (m *customization) server(addr string) gateway.Server {
	v := m.current.Load()
	for _, l := range v.Listeners {
		if l.Enabled && listenerAddr(l) == addr {
			auth := gateway.ProxyAuth{Enabled: l.Auth, Users: map[string]string{}}
			for _, u := range v.Users {
				if slices.Contains(l.Users, u.Username) && activeUser(u) {
					auth.Users[u.Username] = u.Password
				}
			}
			return gateway.Server{ClientPage: m.personalHandler(l.ID), Dial: m.pool.Connect, Protocol: l.Protocol, PrivateClientsOnly: true, Wrap: func(ctx context.Context, c net.Conn, user string) net.Conn {
				return wrapClient(ctx, m.wrapTraffic(v, l, ctx, c, user))
			}, Auth: func() gateway.ProxyAuth { return auth }, Prepare: func(ctx context.Context, user, target string) (context.Context, func(), error) {
				return m.prepare(v, l.ID, l.Profile, l.MaxConnections, user, target, ctx)
			}}
		}
	}
	return gateway.Server{Protocol: "disabled"}
}
func (m *customization) primaryServer() gateway.Server {
	return gateway.Server{ClientPage: m.personalHandler("primary"), Dial: m.pool.Connect, Auth: m.auth.snapshot, Wrap: func(ctx context.Context, c net.Conn, user string) net.Conn { return wrapClient(ctx, c) }, Prepare: func(ctx context.Context, user, target string) (context.Context, func(), error) {
		return m.prepare(m.current.Load(), "primary", "", 1024, user, target, ctx)
	}}
}
func ruleMatch(r customRule, listener, user, target, client string) bool {
	if !r.Enabled || (r.Listener != "" && r.Listener != listener) {
		return false
	}
	host, port, e := net.SplitHostPort(target)
	if e != nil {
		return false
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	val := strings.ToLower(strings.TrimSuffix(r.Value, "."))
	switch r.Type {
	case "all":
		return true
	case "domain":
		return host == val
	case "suffix":
		return host == val || strings.HasSuffix(host, "."+val)
	case "keyword":
		return strings.Contains(host, val)
	case "port":
		return port == r.Value
	case "username":
		return user == r.Value
	case "service":
		return gateway.ServiceFamily(target) == val
	case "cidr", "client-cidr":
		if r.Type == "client-cidr" {
			host = clientIP(client)
		}
		ip, e := netip.ParseAddr(host)
		p, pe := netip.ParsePrefix(r.Value)
		return e == nil && pe == nil && p.Contains(ip)
	}
	return false
}
func (m *customization) decision(v *customConfig, listener, profile, user, target, client string) (gateway.Policy, string, error) {
	for _, u := range v.Users {
		if listener != "primary" && user == u.Username && activeUser(u) && u.Profile != "" {
			profile = u.Profile
			break
		}
	}
	rule := ""
	for _, r := range v.Rules {
		if ruleMatch(r, listener, user, target, client) {
			rule = r.Name
			if r.Profile == "reject" {
				return gateway.Policy{}, rule, errors.New("destination rejected by rule")
			}
			profile = r.Profile
			break
		}
	}
	p, ok := v.profile(profile)
	if profile == "@direct" || profile == "@proxy" || profile == "@intelligent" {
		p = gateway.DefaultPolicy()
		p.Mode = m.pool.RoutingMode()
		p.Direct = profile == "@direct"
		if profile == "@intelligent" {
			p.Mode = gateway.RoutingIntelligent
		}
		ok = true
	}
	if !ok {
		p = gateway.DefaultPolicy()
		p.Mode = m.pool.RoutingMode()
	}
	p.Scope = listener + "|" + profile
	if user != "" {
		p.Identity = user
	}
	if len(p.Sources) > 0 {
		p.SourceFilters = m.sources.filters(p.Sources, v.Sources)
	}
	return p, rule, nil
}
func (m *customization) prepare(v *customConfig, listener, profile string, limit int, user, target string, ctx context.Context) (context.Context, func(), error) {
	var session *clientSession
	if m.clients != nil && clientIP(gateway.ClientAddress(ctx)) != "" {
		var err error
		session, err = m.clients.begin(ctx, clientIP(gateway.ClientAddress(ctx)))
		if err != nil {
			return ctx, nil, err
		}
		ctx = context.WithValue(session.ctx, clientSessionKey{}, session)
		ctx = gateway.WithConnectionObserver(ctx, session.connect)
		if session.policy.Profile != "" && profile == "" {
			if _, ok := v.profile(session.policy.Profile); !ok {
				session.finish()
				return ctx, nil, errors.New("client routing profile unavailable")
			}
			profile = session.policy.Profile
		}
	}
	accepted := false
	defer func() {
		if !accepted && session != nil {
			session.finish()
		}
	}()
	p, rule, e := m.decision(v, listener, profile, user, target, gateway.ClientAddress(ctx))
	if e != nil {
		return ctx, nil, e
	}
	if session != nil {
		m.clients.mu.Lock()
		session.routeKey = routeKey(listener, user, gateway.ClientAddress(ctx))
		p.PersonalRoute = m.clients.disk.Routes[session.routeKey]
		session.selectedRoute = p.PersonalRoute
		m.clients.mu.Unlock()
		mode := gateway.PersonalRoutingMode(p.PersonalRoute)
		explicit := profile != "" || rule != ""
		if listener != "primary" {
			for _, u := range v.Users {
				if u.Username == user && activeUser(u) && u.Profile != "" {
					explicit = true
					break
				}
			}
		}
		if mode != "" && !explicit && p.Mode != gateway.RoutingUnique {
			p.Mode = mode
		}
		session.diagnostic = gateway.IsPortalDiagnostic(ctx)
	}
	key := "listener:" + listener
	ukey := "user:" + user
	ulimit := 0
	if listener != "primary" && user != "" {
		for _, u := range v.Users {
			if u.Username == user && activeUser(u) {
				ulimit = u.MaxConnections
				break
			}
		}
		if ulimit == 0 {
			return ctx, nil, errors.New("user unavailable")
		}
		for _, u := range v.Users {
			if u.Username == user && m.traffic.remaining(user, u.QuotaMiB*1048576) == 0 {
				return ctx, nil, errQuota
			}
		}
	}
	m.activeMu.Lock()
	if m.active[key] >= limit || (ulimit > 0 && m.active[ukey] >= ulimit) {
		m.activeMu.Unlock()
		return ctx, nil, errors.New("connection limit reached")
	}
	m.active[key]++
	if ulimit > 0 {
		m.active[ukey]++
	}
	m.activeMu.Unlock()
	accepted = true
	return gateway.WithPolicy(gateway.WithConnectionIdentity(ctx, listener, user), p), sync.OnceFunc(func() {
		if session != nil {
			session.finish()
		}
		m.activeMu.Lock()
		defer m.activeMu.Unlock()
		m.active[key]--
		if ulimit > 0 {
			m.active[ukey]--
		}
	}), nil
}
func (m *customization) sourcePolicy(id string) sourcePolicy {
	if p, ok := m.current.Load().Sources[id]; ok {
		return p
	}
	return defaultSourcePolicy()
}
func redacted(v *customConfig) customConfig {
	var out customConfig
	b, _ := json.Marshal(v)
	_ = json.Unmarshal(b, &out)
	for i := range out.Users {
		out.Users[i].HasPassword = out.Users[i].Password != ""
		out.Users[i].Password = ""
	}
	return out
}
func (m *customization) routes(mux *http.ServeMux) {
	if m.timezone != nil {
		m.timezone.routes(mux)
	}
	mux.HandleFunc("POST /api/routing/preview", m.routingPreview)
	mux.HandleFunc("GET /api/customization/personal-route", m.adminPersonalRoute)
	mux.HandleFunc("PUT /api/customization/personal-route", m.adminPersonalRoute)
	mux.HandleFunc("GET /api/customization", func(w http.ResponseWriter, r *http.Request) { respond(w, redacted(m.current.Load())) })
	update := func(w http.ResponseWriter, r *http.Request) {
		var v customConfig
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		d.DisallowUnknownFields()
		if d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid configuration", 400)
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		old := m.current.Load()
		if v.Version != old.Version {
			http.Error(w, "configuration changed; reload before saving", 409)
			return
		}
		for i := range v.Users {
			v.Users[i].HasPassword = false
			if v.Users[i].Password == "" {
				for _, u := range old.Users {
					if u.Username == v.Users[i].Username {
						v.Users[i].Password = u.Password
						break
					}
				}
			}
		}
		if e := m.validate(v); e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		if r.Method == "POST" {
			respond(w, map[string]bool{"valid": true})
			return
		}
		v.PresetsRemoved = true
		v.Version++
		if e := m.apply(v, true); e != nil {
			http.Error(w, e.Error(), 409)
			return
		}
		respond(w, redacted(m.current.Load()))
	}
	mux.HandleFunc("PUT /api/customization", update)
	mux.HandleFunc("POST /api/customization/validate", update)
	m.historyRoutes(mux)
	m.usageRoutes(mux)
	m.clientRoutes(mux)
	m.listenerRuntimeRoutes(mux)
	mux.HandleFunc("POST /api/customization/diagnostics", m.diagnose)
}
func (m *customization) diagnose(w http.ResponseWriter, r *http.Request) {
	select {
	case m.diagnostics <- struct{}{}:
		defer func() { <-m.diagnostics }()
	default:
		http.Error(w, "another diagnostic is running", 429)
		return
	}
	var x struct {
		Type, Target, Profile, Listener, Username, ProxyID string
		Count                                              int
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&x) != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	v := m.current.Load()
	if x.Listener == "" {
		x.Listener = "primary"
	}
	if x.Profile == "" {
		for _, l := range v.Listeners {
			if l.ID == x.Listener {
				x.Profile = l.Profile
				break
			}
		}
	}
	start := time.Now()
	if x.Type == "dns" {
		ip, e := m.pool.DiagnosticDNS(ctx, x.Target)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		respond(w, map[string]any{"ip": ip, "elapsedMs": time.Since(start).Milliseconds()})
		return
	}
	if x.Type == "ip" {
		u, err := url.Parse(m.pool.ProbeURL())
		if err != nil || u.Scheme != "https" {
			http.Error(w, "invalid exit probe", 400)
			return
		}
		port := u.Port()
		if port == "" {
			port = "443"
		}
		x.Target = net.JoinHostPort(u.Hostname(), port)
	}
	if !gateway.ValidTarget(x.Target) {
		http.Error(w, "target must be host:port", 400)
		return
	}
	p, rule, e := m.decision(v, x.Listener, x.Profile, x.Username, x.Target, "")
	if e != nil {
		respond(w, map[string]any{"rule": rule, "rejected": true})
		return
	}
	if x.ProxyID != "" {
		if _, ok := m.pool.Proxy(x.ProxyID); !ok {
			http.Error(w, "unknown proxy ID", 404)
			return
		}
		p.AllowedIDs = map[string]bool{x.ProxyID: true}
	}
	if x.Type == "rule" {
		action := "proxy"
		if p.Direct {
			action = "direct"
		}
		respond(w, map[string]any{"rule": rule, "action": action, "mode": p.Mode, "policy": p})
		return
	}
	if x.Type == "https" || x.Type == "ip" {
		result, err := m.httpsDiagnostic(ctx, x.Target, p, x.Type == "ip")
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		result["rule"] = rule
		result["mode"] = p.Mode
		respond(w, result)
		return
	}
	if x.Type == "rotation" {
		rows := m.pool.DiagnosticBatch(ctx, x.Target, p, x.Count)
		ips := map[string]bool{}
		success := 0
		for _, r := range rows {
			if r.Error == "" {
				success++
				ips[r.IP] = true
			}
		}
		respond(w, map[string]any{"connections": rows, "success": success, "uniqueIPs": len(ips), "note": "Parallel TCP dials held until all attempts complete; exit addresses are last verified values"})
		return
	}
	if x.Type != "tcp" && x.Type != "telegram" {
		http.Error(w, "unknown test", 400)
		return
	}
	ip, elapsed, e := m.pool.Diagnostic(ctx, x.Target, p)
	if e != nil {
		http.Error(w, e.Error(), 502)
		return
	}
	respond(w, map[string]any{"ip": ip, "elapsedMs": elapsed.Milliseconds(), "mode": p.Mode, "rule": rule, "note": "TCP dial only; application response is not verified"})
}

func (m *customization) httpsDiagnostic(ctx context.Context, target string, p gateway.Policy, lookup bool) (map[string]any, error) {
	start := time.Now()
	conn, done, e := m.pool.Connect(gateway.WithPolicy(gateway.WithTrafficCategory(ctx, "diagnostics"), p), target)
	if e != nil {
		return nil, e
	}
	defer done()
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	dialMs := time.Since(start).Milliseconds()
	host, _, _ := net.SplitHostPort(target)
	secure := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	t := time.Now()
	if e = secure.HandshakeContext(ctx); e != nil {
		return nil, errors.New("TLS handshake failed: " + e.Error())
	}
	tlsMs := time.Since(t).Milliseconds()
	endpoint := "https://" + target + "/"
	if lookup {
		endpoint = m.pool.ProbeURL()
	}
	req, e := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if e != nil {
		return nil, e
	}
	req.Close = true
	t = time.Now()
	if e = req.Write(secure); e != nil {
		return nil, e
	}
	resp, e := http.ReadResponse(bufio.NewReader(secure), req)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	out := map[string]any{"dialMs": dialMs, "tlsMs": tlsMs, "responseHeadersMs": time.Since(t).Milliseconds(), "httpStatus": resp.StatusCode, "totalMs": time.Since(start).Milliseconds()}
	if lookup {
		b, e := io.ReadAll(io.LimitReader(resp.Body, 128))
		if e != nil {
			return nil, e
		}
		ip, e := netip.ParseAddr(strings.TrimSpace(string(b)))
		if e != nil || resp.StatusCode != 200 {
			return nil, errors.New("exit probe did not return an IP")
		}
		out["observedIP"] = ip.String()
	}
	return out, nil
}
