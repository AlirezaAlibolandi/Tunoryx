package main

import (
	"bytes"
	"fmt"
	"html/template"
 "net"
 "net/http"
 "strconv"
 "sort"
 "strings"

 
)

func clientVolume(n int64) string {
	value := float64(n)
	for _, unit := range []string{"B", "KiB", "MiB", "GiB", "TiB"} {
		if value < 1024 || unit == "TiB" {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
		value /= 1024
	}
	return ""
}

var clientStyles, _ = dashboardAssets.ReadFile("web/client.css")

var personalPage = template.Must(template.New("client.html").Funcs(template.FuncMap{
	"portalCSS": func() template.CSS { return template.CSS(clientStyles) },
	"volume": clientVolume,
	"total":  clientTotal,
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
	clientSummary
 Live usageLive
	Groups map[string][]routeOption
	Selected, Message, Login string
	Proxy, NeedsAuth bool
 Listeners []routeOption
 Listener string
}

func (m *customization) usageHome(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "same-origin")
	listener := r.URL.Query().Get("listener")
	if listener == "" { listener = "primary" }
	choices := []routeOption{{"primary", fmt.Sprintf("ورودی اصلی · %d", m.primary)}}
	policy := m.auth.snapshot()
	found := listener == "primary"
	for _, l := range m.current.Load().Listeners {
		if !l.Enabled { continue }
		choices = append(choices, routeOption{l.ID, fmt.Sprintf("%s · %d", l.Name, l.Port)})
		if listener == l.ID {
			server := m.server(listenerAddr(l))
			if server.Auth != nil { policy = server.Auth(); found = true }
		}
	}
	if !found { http.Error(w,"ورودی پیدا نشد",404); return }
	w.Header().Set("Content-Type","text/html; charset=utf-8")
	user := ""
	if policy.Enabled { user = usageIdentity(r,listener,policy) }
	if r.Method == http.MethodGet && r.URL.Query().Get("live") == "1" {
		respond(w,m.liveUsage(clientIP(r.RemoteAddr),listener,user,!policy.Enabled || user != ""))
		return
	}
	message := ""
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w,r.Body,4096)
		if err := r.ParseForm(); err != nil { http.Error(w,"درخواست نامعتبر",400); return }
		if policy.Enabled {
			user = r.PostForm.Get("username")
			if !policy.Authenticate(user,r.PostForm.Get("password")) {
				user = ""
				message = "نام کاربری یا رمز پروکسی درست نیست."
				w.WriteHeader(http.StatusUnauthorized)
			} else { rememberUsage(w,r,user,listener,policy) }
		}
	}
	page := usagePage{Login:"/login", Listeners:choices, Listener:listener, NeedsAuth:policy.Enabled, Message:message}
	w.Header().Set("Content-Type","text/html; charset=utf-8")
	w.Write(m.renderUsage(r.RemoteAddr,user,r,page))
}

func (m *customization) personalHandler(listener string) func(string, string, *http.Request) []byte {
	return func(peer, user string, req *http.Request) []byte {
		page := usagePage{Proxy:true, Listener:listener}
		if addr, ok := req.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
			host, _, err := net.SplitHostPort(addr.String())
			if err == nil { page.Login = "http://" + net.JoinHostPort(host, strconv.Itoa(m.admin)) + "/login" }
		}
		return m.renderUsage(peer,user,req,page)
	}
}

func (m *customization) renderUsage(peer,user string, req *http.Request, page usagePage) []byte {
		ip := clientIP(peer)
		page.IP = ip
		groups, options := m.routeCatalog()
		page.Groups = groups
		key := routeKey(page.Listener, user, peer)
		if m.clients != nil {
			c := m.clients
			c.mu.Lock()
			if record := c.disk.Clients[ip]; record != nil { page.clientSummary = c.summary(record) }
			if !page.NeedsAuth || user != "" { page.Selected = c.disk.Routes[key] }
			c.mu.Unlock()
			if req.Method == http.MethodPost && req.PostFormValue("action") != "view" && page.Message == "" {
				if err := req.ParseForm(); err != nil || len(req.PostForm["route"]) != 1 || !options[req.PostForm.Get("route")] {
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
		page.Live = m.liveUsage(ip,page.Listener,user,!page.NeedsAuth || user != "")
		page.Selected = page.Live.Route
		if !options[page.Selected] {
			page.Groups["مسیر قبلی"] = []routeOption{{page.Selected, "فعلاً در دسترس نیست · "+strings.TrimPrefix(page.Selected,"node:")}}
		}
		var body bytes.Buffer
		if err := personalPage.Execute(&body, page); err != nil { return []byte("نمایش اطلاعات امکان‌پذیر نیست.") }
		return body.Bytes()
}

func (s clientSummary) TotalBytes() int64 {
	return clientTotal(s.trafficCounter)
}

func (m *customization) routeCatalog() (map[string][]routeOption, map[string]bool) {
		groups := map[string][]routeOption{}
		options := map[string]bool{"": true}
		nodes, _ := m.pool.ProxyPage(nil, "", "healthy", "", 0, 100000)
		for _, n := range nodes {
			region := n.Region
			group := "کشور " + region
			if region == "unknown" { group = "کشور نامشخص" }
			id := "node:" + n.ID
			groups[group] = append(groups[group], routeOption{id, n.Protocol + " · " + n.ID[:min(10,len(n.ID))]})
			options[id] = true
			for _, option := range []routeOption{{"proto:"+n.Protocol, "پروتکل " + n.Protocol}, {"region:"+region, group}} {
				if !options[option.Value] {
					groups["انتخاب گروه"] = append(groups["انتخاب گروه"], option)
					options[option.Value] = true
				}
			}
		}
		sort.Slice(groups["انتخاب گروه"], func(i,j int) bool { return groups["انتخاب گروه"][i].Label < groups["انتخاب گروه"][j].Label })
	return groups, options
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
