package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"tunoryx/internal/gateway"
)

var usageSigningKey = rand.Text()

func usageSignature(user, listener, ip, expiry string, policy gateway.ProxyAuth) string {
	secret, exists := policy.Users[user]
	if !exists {
		secret = policy.Password
	}
	mac := hmac.New(sha256.New, []byte(usageSigningKey))
	json.NewEncoder(mac).Encode([]string{user, listener, ip, expiry, secret})
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func rememberUsage(w http.ResponseWriter, r *http.Request, user, listener string, policy gateway.ProxyAuth) {
	expiry := time.Now().UTC().Add(2 * time.Hour)
	stamp := expiry.Format(time.RFC3339)
	value := strings.Join([]string{base64.RawURLEncoding.EncodeToString([]byte(user)), stamp, usageSignature(user, listener, clientIP(r.RemoteAddr), stamp, policy)}, "|")
	http.SetCookie(w, &http.Cookie{Name: "tunoryx_usage_" + listener, Value: value, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, Expires: expiry})
}

func usageIdentity(r *http.Request, listener string, policy gateway.ProxyAuth) string {
	cookie, err := r.Cookie("tunoryx_usage_" + listener)
	if err != nil {
		return ""
	}
	parts := strings.Split(cookie.Value, "|")
	if len(parts) != 3 {
		return ""
	}
	name, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return ""
	}
	user := string(name)
	_, allowed := policy.Users[user]
	if !allowed && user != policy.Username {
		return ""
	}
	expiry, err := time.Parse(time.RFC3339, parts[1])
	if err != nil || !time.Now().Before(expiry) {
		return ""
	}
	expected := usageSignature(user, listener, clientIP(r.RemoteAddr), parts[1], policy)
	if !hmac.Equal([]byte(expected), []byte(parts[2])) {
		return ""
	}
	return user
}

type portalStats struct {
	UsageEstimated                            bool
	Today, Month, Total, Downloaded, Uploaded int64
	DownMbps, UpMbps                          float64
	Active                                    int
	MonthlyLimit, MonthlyRemaining            int64
	MonthlyPercent                            int
}

func portalStatsFor(s clientSummary) *portalStats {
	v := &portalStats{
		UsageEstimated: s.UsageEstimated, Today: clientTotal(s.Today), Month: clientTotal(s.Month), Total: clientTotal(s.trafficCounter),
		Downloaded: s.Downloaded, Uploaded: s.Uploaded, Active: s.Active,
		DownMbps:     float64(max(0, s.DownloadRate)) * 8 / 1e6,
		UpMbps:       float64(max(0, s.UploadRate)) * 8 / 1e6,
		MonthlyLimit: s.Effective.MonthlyMiB * 1048576,
	}
	if v.MonthlyLimit > 0 {
		v.MonthlyRemaining = max(0, v.MonthlyLimit-v.Month)
		v.MonthlyPercent = int(min(100.0, max(0.0, float64(v.Month)*100/float64(v.MonthlyLimit))))
	}
	return v
}

type usageLive struct {
	TimeZone string
	Known    bool
	Route    string
	Exits    []gateway.ClientExitView
	Stats    *portalStats
	History  []portalExitEvent
}

func (v usageLive) TunnelCount() int {
	count := 0
	for _, exit := range v.Exits {
		count += exit.Count
	}
	return count
}

func (v usageLive) MainExit() *gateway.ClientExitView {
	if len(v.Exits) == 0 {
		return nil
	}
	best := &v.Exits[0]
	for i := 1; i < len(v.Exits); i++ {
		if v.Exits[i].Count > best.Count {
			best = &v.Exits[i]
		}
	}
	return best
}

func (v usageLive) RouteLabel() string {
	if !v.Known {
		return "تأیید نشده"
	}
	if v.Route == "" {
		return "خودکار"
	}
	kind, value, _ := strings.Cut(v.Route, ":")
	switch kind {
	case "mode":
		return portalModeLabel(value)
	case "regions":
		return "کشورهای ترجیحی · " + value
	case "region":
		return "کشور · " + value
	case "proto":
		return "پروتکل · " + value
	case "node":
		return "کانفیگ · " + value[:min(10, len(value))]
	default:
		return "مسیر انتخابی"
	}
}

func (m *customization) liveUsage(ip, listener, user string, known bool) usageLive {
	loc := m.timezone.location()
	view := usageLive{Known: known, TimeZone: loc.String()}
	if !known || m.clients == nil {
		return view
	}
	m.clients.mu.Lock()
	view.Route = m.clients.disk.Routes[routeKey(listener, user, ip)]
	if record := m.clients.disk.Clients[ip]; record != nil {
		view.Stats = portalStatsFor(m.clients.summaryAt(record, time.Now().In(loc)))
		view.History = append([]portalExitEvent(nil), record.RouteHistory[routeKey(listener, user, ip)]...)
		for i := range view.History {
			if !view.History[i].CountryVerified {
				view.History[i].Region = "unknown"
			}
		}
	}
	m.clients.mu.Unlock()
	view.Exits = m.pool.ClientExits(listener, user, ip)
	return view
}
