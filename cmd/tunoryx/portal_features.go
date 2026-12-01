package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"tunoryx/internal/gateway"
)

func portalModeLabel(mode string) string {
	switch mode {
	case gateway.RoutingIntelligent:
		return "هوشمند خودکار · Intelligent Auto"
	case "balanced":
		return "متعادل · Smart Balanced"
	case "fastest":
		return "سرعت بالا · Fastest"
	case "latency":
		return "کمترین تأخیر · Lowest Latency"
	case "reliable":
		return "پایداری · Most Reliable"
	case "sticky":
		return "حفظ IP · Sticky Client"
	}
	return "خودکار"
}

func validPortalRoute(route string, options map[string]bool) bool {
	if options[route] {
		return true
	}
	regions := gateway.PreferredRegions(route)
	if len(regions) == 0 {
		return false
	}
	for _, region := range regions {
		if !options["region:"+region] {
			return false
		}
	}
	return true
}

type portalCountry struct {
	Code          string
	Count, Unique int
	Latency       int64
}

func portalCountries(nodes []gateway.Result) []portalCountry {
	type aggregate struct {
		portalCountry
		sum     int64
		samples int64
		ips     map[string]bool
	}
	groups := map[string]*aggregate{}
	for _, n := range nodes {
		if n.Status != "healthy" {
			continue
		}
		code := n.Region
		if code == "" {
			code = "unknown"
		}
		a := groups[code]
		if a == nil {
			a = &aggregate{portalCountry: portalCountry{Code: code}, ips: map[string]bool{}}
			groups[code] = a
		}
		a.Count++
		if n.IP != "" {
			a.ips[n.IP] = true
		}
		if n.Latency > 0 {
			a.sum += n.Latency
			a.samples++
		}
	}
	out := make([]portalCountry, 0, len(groups))
	for _, a := range groups {
		a.Unique = len(a.ips)
		if a.samples > 0 {
			a.Latency = a.sum / a.samples
		}
		out = append(out, a.portalCountry)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Latency == b.Latency {
			return a.Code < b.Code
		}
		if a.Latency == 0 {
			return false
		}
		if b.Latency == 0 {
			return true
		}
		return a.Latency < b.Latency
	})
	return out
}

type portalExitEvent struct {
	Service                                         string `json:"Service,omitempty"`
	CountryVerified                                 bool
	IP, PreviousIP, Protocol, Region, Route, Reason string
	LatencyMS                                       int64
	At                                              time.Time
}

func recordPortalExit(r *clientRecord, key, route string, c gateway.Connection) {
	if key == "" || c.IP == "" {
		return
	}
	if r.RouteHistory == nil {
		r.RouteHistory = map[string][]portalExitEvent{}
	}
	events := r.RouteHistory[key]
	if len(events) == 0 && len(r.RouteHistory) >= 32 {
		return
	}
	e := portalExitEvent{Service: c.Service, IP: c.IP, Protocol: c.Protocol, Region: c.Region, CountryVerified: c.Region != "" && c.Region != "unknown", Route: route, LatencyMS: c.LatencyMS, At: time.Now().UTC(), Reason: "first"}
	for _, last := range events {
		if last.Service != c.Service {
			continue
		}
		if last.IP == c.IP {
			return
		}
		e.PreviousIP = last.IP
		e.Reason = "changed"
		if last.Route != route {
			e.Reason = "route"
		} else if c.Fallback {
			e.Reason = "fallback"
		}
		break
	}
	events = append([]portalExitEvent{e}, events...)
	r.RouteHistory[key] = events[:min(50, len(events))]
}
func (e portalExitEvent) Label() string {
	switch e.Reason {
	case "first":
		return "اولین خروجی ثبت‌شده"
	case "route":
		return "انتخاب جدید پس از تغییر مسیر"
	case "fallback":
		return "تلاش جایگزین موفق"
	default:
		return "خروجی متفاوت در اتصال جدید"
	}
}

type portalCheck struct {
	Name, Detail string
	OK           bool
	Millis       int64
}

var portalProbeSlots = make(chan struct{}, 2)
var portalProbeRate = struct {
	sync.Mutex
	last map[string]time.Time
}{last: map[string]time.Time{}}

func allowPortalProbe(ip string) bool {
	portalProbeRate.Lock()
	defer portalProbeRate.Unlock()
	now := time.Now()
	for k, t := range portalProbeRate.last {
		if now.Sub(t) >= time.Minute {
			delete(portalProbeRate.last, k)
		}
	}
	if _, exists := portalProbeRate.last[ip]; exists || len(portalProbeRate.last) >= 4096 {
		return false
	}
	portalProbeRate.last[ip] = now
	return true
}
func (m *customization) portalDiagnostic(w http.ResponseWriter, r *http.Request, s gateway.Server, auth gateway.ProxyAuth, user string) {
	ip := clientIP(r.RemoteAddr)
	addr, err := netip.ParseAddr(ip)
	if err != nil || (auth.Enabled && user == "") || ((!auth.Enabled || s.PrivateClientsOnly) && !addr.IsPrivate() && !addr.IsLoopback()) {
		http.Error(w, "access denied", 403)
		return
	}
	if s.Prepare == nil || s.Dial == nil {
		http.Error(w, "listener unavailable", 503)
		return
	}
	select {
	case portalProbeSlots <- struct{}{}:
		defer func() { <-portalProbeSlots }()
	default:
		http.Error(w, "diagnostic busy", 429)
		return
	}
	if !allowPortalProbe(ip) {
		http.Error(w, "retry in one minute", 429)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 24*time.Second)
	defer cancel()
	emit, complete := portalCheckWriter(w, r.URL.Query().Get("stream") == "1")
	emit(portalCheck{Name: "دسترسی به پنل", OK: true, Detail: "درخواست مرورگر به پنل رسید."})
	emit(portalCheck{Name: "احراز هویت", OK: true, Detail: "دسترسی به این ورودی تأیید شد."})
	start := time.Now()
	dnsCtx, stopDNS := context.WithTimeout(ctx, 3*time.Second)
	_, err = m.pool.DiagnosticDNS(dnsCtx, "api.ipify.org")
	stopDNS()
	emit(portalCheck{Name: "DNS میزبان", OK: err == nil, Millis: time.Since(start).Milliseconds(), Detail: probeDetail(err, "نام دامنه از طریق DNS میزبان حل شد.")})
	for _, test := range []struct {
		name, host, path string
		speed            bool
	}{{"HTTPS و IP خروجی", "api.ipify.org", "/", false}, {"TCP تلگرام", "api.telegram.org", "", false}, {"نمونه سرعت دانلود", "speed.cloudflare.com", "/__down?bytes=262144", true}} {
		step, stop := context.WithTimeout(ctx, 7*time.Second)
		start = time.Now()
		detail, e := portalDialCheck(step, s, r.RemoteAddr, user, test.host, test.path, test.speed)
		stop()
		emit(portalCheck{Name: test.name, OK: e == nil, Millis: time.Since(start).Milliseconds(), Detail: probeDetail(e, detail)})
	}
	complete()
}
func portalCheckWriter(w http.ResponseWriter, streaming bool) (func(portalCheck), func()) {
	rows := make([]portalCheck, 0, 6)
	stream := streaming
	flusher, canFlush := w.(http.Flusher)
	stream = stream && canFlush
	if stream {
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
	}
	encoder := json.NewEncoder(w)
	emit := func(row portalCheck) {
		rows = append(rows, row)
		if stream {
			if encoder.Encode(row) == nil {
				flusher.Flush()
			}
		}
	}
	return emit, func() {
		if stream {
			if encoder.Encode(struct{ Done bool }{true}) == nil {
				flusher.Flush()
			}
		} else {
			respond(w, rows)
		}
	}
}
func probeDetail(err error, success string) string {
	if err != nil {
		return "آزمون موفق نشد؛ مسیر سالم، محدودیت دسترسی و زمان پاسخ را بررسی کنید."
	}
	return success
}
func portalDialCheck(ctx context.Context, s gateway.Server, peer, user, host, path string, speed bool) (string, error) {
	target := net.JoinHostPort(host, "443")
	ctx, finish, err := s.Prepare(gateway.WithPortalDiagnostic(ctx, peer), user, target)
	if err != nil {
		return "", err
	}
	defer finish()
	conn, release, err := s.Dial(ctx, target)
	if err != nil {
		return "", err
	}
	defer release()
	defer conn.Close()
	if s.Wrap != nil {
		conn = s.Wrap(ctx, conn, user)
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if d, ok := ctx.Deadline(); ok {
		conn.SetDeadline(d)
	}
	if path == "" {
		return "اتصال TCP به API تلگرام برقرار شد؛ آزمون MTProto نیست.", nil
	}
	secure := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	if err = secure.HandshakeContext(ctx); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+host+path, nil)
	if err != nil {
		return "", err
	}
	req.Close = true
	if err = req.Write(secure); err != nil {
		return "", err
	}
	resp, err := http.ReadResponse(bufio.NewReader(secure), req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", errors.New("unexpected status")
	}
	start := time.Now()
	limit := int64(128)
	if speed {
		limit = 262144
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return "", err
	}
	if speed {
		if len(b) != int(limit) {
			return "", errors.New("incomplete sample")
		}
		return fmtSpeed(float64(len(b)) * 8 / 1e6 / max(time.Since(start).Seconds(), 0.001)), nil
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(string(b)))
	if err != nil {
		return "", err
	}
	return "IP مشاهده‌شده: " + ip.String(), nil
}
func fmtSpeed(mbps float64) string {
	return fmt.Sprintf("%.2f Mbps · نمونه 256 KiB از سرور", mbps)
}
