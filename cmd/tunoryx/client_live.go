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
	expiry := time.Now().UTC().Add(2*time.Hour)
	stamp := expiry.Format(time.RFC3339)
	value := strings.Join([]string{base64.RawURLEncoding.EncodeToString([]byte(user)), stamp, usageSignature(user,listener,clientIP(r.RemoteAddr),stamp,policy)}, "|")
	http.SetCookie(w, &http.Cookie{Name:"tunoryx_usage_"+listener, Value:value, Path:"/", HttpOnly:true, Secure:r.TLS!=nil, SameSite:http.SameSiteStrictMode, Expires:expiry})
}

func usageIdentity(r *http.Request, listener string, policy gateway.ProxyAuth) string {
	cookie, err := r.Cookie("tunoryx_usage_"+listener)
	if err != nil { return "" }
	parts := strings.Split(cookie.Value,"|")
	if len(parts)!=3 { return "" }
	name, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil { return "" }
	user := string(name)
	_, allowed := policy.Users[user]
	if !allowed && user != policy.Username { return "" }
	expiry, err := time.Parse(time.RFC3339,parts[1])
	if err != nil || !time.Now().Before(expiry) { return "" }
	expected := usageSignature(user,listener,clientIP(r.RemoteAddr),parts[1],policy)
	if !hmac.Equal([]byte(expected),[]byte(parts[2])) { return "" }
	return user
}

type usageLive struct {
	Known bool
	Route string
	Exits []gateway.ClientExitView
}

func (m *customization) liveUsage(ip, listener, user string, known bool) usageLive {
	view := usageLive{Known:known}
	if !known { return view }
	m.clients.mu.Lock()
	view.Route = m.clients.disk.Routes[routeKey(listener,user,ip)]
	m.clients.mu.Unlock()
	view.Exits = m.pool.ClientExits(listener,user,ip)
	return view
}
