package main

import (
	"bytes"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"tunoryx/internal/gateway"
)

func formatByteQuantity(value float64) string {
	value = max(0, value)
	for i, unit := range []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"} {
		if value < 1024 || i == 6 {
			if i == 0 {
				return fmt.Sprintf("%.0f %s", value, unit)
			}
			return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", value), "0"), ".") + " " + unit
		}
		value /= 1024
	}
	return "0 B"
}

func clientVolume(n int64) string { return formatByteQuantity(float64(n)) }

func clientSpeed(mbps float64) string { return formatByteQuantity(mbps*125000) + "/s" }

var clientStyles, _ = dashboardAssets.ReadFile("web/client.css")

var personalPage = template.Must(template.New("client.html").Funcs(template.FuncMap{
	"displayTime": portalDisplayTime,
	"portalCSS":   func() template.CSS { return template.CSS(clientStyles) },
	"volume":      clientVolume,
	"speed":       clientSpeed,
	"total":       clientTotal,
}).ParseFS(dashboardAssets, "web/client.html"))

type routeOption struct {
	Value, Label string
}

func routeKey(listener, user, peer string) string {
	if user == "" {
		return listener + "/ip/" + clientIP(peer)
	}
	return listener + "/user/" + user
}

type usagePage struct {
	DisplayLocation *time.Location
	clientSummary
	Live                     usageLive
	Groups                   map[string][]routeOption
	Selected, Message, Login string
	Proxy, NeedsAuth         bool
	Listeners                []routeOption
	Listener                 string
	Countries                []portalCountry
}

func (m *customization) usageHome(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "same-origin")
	listener := r.URL.Query().Get("listener")
	if listener == "" {
		listener = "primary"
	}
	choices := []routeOption{{"primary", fmt.Sprintf("ورودی اصلی · %d", m.primary)}}
	policy := m.auth.snapshot()
	server := m.primaryServer()
	found := listener == "primary"
	for _, l := range m.current.Load().Listeners {
		if !l.Enabled {
			continue
		}
		choices = append(choices, routeOption{l.ID, fmt.Sprintf("%s · %d", l.Name, l.Port)})
		if listener == l.ID {
			server = m.server(listenerAddr(l))
			if server.Auth != nil {
				policy = server.Auth()
				found = true
			}
		}
	}
	if !found {
		http.Error(w, "ورودی پیدا نشد", 404)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	user := ""
	if policy.Enabled {
		user = usageIdentity(r, listener, policy)
	}
	if r.Method == http.MethodGet && r.URL.Query().Get("live") == "1" {
		respond(w, m.liveUsage(clientIP(r.RemoteAddr), listener, user, !policy.Enabled || user != ""))
		return
	}
	message := ""
	if r.Method == http.MethodPost {
		if r.URL.Query().Get("diagnostic") == "1" {
			m.portalDiagnostic(w, r, server, policy, user)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "درخواست نامعتبر", 400)
			return
		}
		if policy.Enabled {
			user = r.PostForm.Get("username")
			if !policy.Authenticate(user, r.PostForm.Get("password")) {
				user = ""
				message = "نام کاربری یا رمز پروکسی درست نیست."
				w.WriteHeader(http.StatusUnauthorized)
			} else {
				rememberUsage(w, r, user, listener, policy)
			}
		}
	}
	page := usagePage{Login: "/login", Listeners: choices, Listener: listener, NeedsAuth: policy.Enabled, Message: message}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(m.renderUsage(r.RemoteAddr, user, r, page))
}

func (m *customization) personalHandler(listener string) func(string, string, *http.Request) []byte {
	return func(peer, user string, req *http.Request) []byte {
		page := usagePage{Proxy: true, Listener: listener}
		if addr, ok := req.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
			host, _, err := net.SplitHostPort(addr.String())
			if err == nil {
				page.Login = "http://" + net.JoinHostPort(host, strconv.Itoa(m.admin)) + "/login"
			}
		}
		return m.renderUsage(peer, user, req, page)
	}
}

func (m *customization) renderUsage(peer, user string, req *http.Request, page usagePage) []byte {
	ip := clientIP(peer)
	page.IP = ip
	groups, options, countries := m.portalCatalog()
	page.Groups = groups
	page.Countries = countries
	key := routeKey(page.Listener, user, peer)
	if m.clients != nil {
		c := m.clients
		c.mu.Lock()
		if record := c.disk.Clients[ip]; record != nil {
			page.clientSummary = c.summary(record)
		}
		if !page.NeedsAuth || user != "" {
			page.Selected = c.disk.Routes[key]
		}
		c.mu.Unlock()
		if req.Method == http.MethodPost && req.PostFormValue("action") != "view" && page.Message == "" && (!page.NeedsAuth || user != "") {
			if err := req.ParseForm(); err != nil || len(req.PostForm["route"]) != 1 || !validPortalRoute(req.PostForm.Get("route"), options) {
				page.Message = "انتخاب معتبر نیست؛ فهرست را دوباره بررسی کنید."
			} else {
				value := req.PostForm.Get("route")
				if err := c.saveRoute(key, value); err != nil {
					page.Message = "ذخیرهٔ انتخاب انجام نشد."
				} else {
					page.Selected = value
					page.Message = "مسیر انتخابی اعمال شد."
				}
			}
		}
	}
	page.Live = m.liveUsage(ip, page.Listener, user, !page.NeedsAuth || user != "")
	page.DisplayLocation = m.timezone.location()
	page.Live.TimeZone = page.DisplayLocation.String()
	page.Selected = page.Live.Route
	if !options[page.Selected] {
		label := "فعلاً در دسترس نیست · " + strings.TrimPrefix(page.Selected, "node:")
		if len(gateway.PreferredRegions(page.Selected)) > 0 {
			label = "کشورهای ترجیحی · " + strings.TrimPrefix(page.Selected, "regions:")
		}
		page.Groups["مسیر قبلی"] = []routeOption{{page.Selected, label}}
	}
	var body bytes.Buffer
	if err := personalPage.Execute(&body, page); err != nil {
		return []byte("نمایش اطلاعات امکان‌پذیر نیست.")
	}
	return body.Bytes()
}

func (s clientSummary) TotalBytes() int64 {
	return clientTotal(s.trafficCounter)
}

func (m *customization) routeCatalog() (map[string][]routeOption, map[string]bool) {
	groups, options, _ := m.portalCatalog()
	return groups, options
}
func (m *customization) portalCatalog() (map[string][]routeOption, map[string]bool, []portalCountry) {
	groups := map[string][]routeOption{}
	options := map[string]bool{"": true}
	for _, mode := range []string{gateway.RoutingIntelligent, "balanced", "fastest", "latency", "reliable", "sticky"} {
		id := "mode:" + mode
		groups["حالت اتصال"] = append(groups["حالت اتصال"], routeOption{id, portalModeLabel(mode)})
		options[id] = true
	}
	nodes, _ := m.pool.ProxyPage(nil, "", "healthy", "", 0, 100000)
	for _, n := range nodes {
		region := n.Region
		group := "کشور " + region
		if region == "unknown" {
			group = "کشور نامشخص"
		}
		id := "node:" + n.ID
		groups[group] = append(groups[group], routeOption{id, n.Protocol + " · " + n.ID[:min(10, len(n.ID))]})
		options[id] = true
		for _, option := range []routeOption{{"proto:" + n.Protocol, "پروتکل " + n.Protocol}, {"region:" + region, group}} {
			if !options[option.Value] {
				groups["انتخاب گروه"] = append(groups["انتخاب گروه"], option)
				options[option.Value] = true
			}
		}
	}
	sort.Slice(groups["انتخاب گروه"], func(i, j int) bool {
		return groups["انتخاب گروه"][i].Label < groups["انتخاب گروه"][j].Label
	})
	return groups, options, portalCountries(nodes)
}

func (c *clientManager) saveRoute(key, value string) error {
	c.flushMu.Lock()
	defer c.flushMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	old, exists := c.disk.Routes[key]
	if old == value {
		return nil
	}
	if c.disk.Routes == nil {
		c.disk.Routes = map[string]string{}
	}
	if value == "" {
		delete(c.disk.Routes, key)
	} else {
		c.disk.Routes[key] = value
	}
	c.revision++
	if err := c.persistLocked(); err != nil {
		if exists {
			c.disk.Routes[key] = old
		} else {
			delete(c.disk.Routes, key)
		}
		return err
	}
	for _, runtime := range c.runtime {
		for session := range runtime.sessions {
			if session.routeKey == key {
				session.cancel()
			}
		}
	}
	return nil
}
