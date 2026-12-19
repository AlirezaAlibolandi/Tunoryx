package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"
	"tunoryx/internal/logging"
	"unicode"
)

type requestLogKey struct{}
type requestLog struct {
	event   logging.Event
	started time.Time
	trace   bool
}

func beginRequestLog(ctx context.Context, c net.Conn) (context.Context, *requestLog) {
	m := logging.Current()
	if m == nil || !m.Settings().Traffic {
		return ctx, nil
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return ctx, nil
	}
	peer, _, err := net.SplitHostPort(c.RemoteAddr().String())
	if err != nil {
		peer = ""
	} else if addr, e := netip.ParseAddr(peer); e == nil {
		peer = addr.WithZone("").Unmap().String()
	}
	r := &requestLog{started: time.Now(), trace: m.Settings().Trace, event: logging.Event{Kind: "traffic", RequestID: hex.EncodeToString(id[:]), Client: peer, Status: "INVALID_REQUEST"}}
	return context.WithValue(ctx, requestLogKey{}, r), r
}
func getRequestLog(ctx context.Context) *requestLog {
	r, _ := ctx.Value(requestLogKey{}).(*requestLog)
	return r
}
func safeDestination(target string) string {
	host, port, err := net.SplitHostPort(target)
	if err != nil || len(host) == 0 || len(host) > 253 || len(port) == 0 || len(port) > 5 {
		return ""
	}
	if net.ParseIP(host) == nil {
		for _, c := range host {
			if !(unicode.IsLetter(c) || unicode.IsDigit(c) || c == '.' || c == '-' || c == '_') {
				return ""
			}
		}
	}
	for _, c := range port {
		if c < '0' || c > '9' {
			return ""
		}
	}
	return net.JoinHostPort(strings.ToLower(host), port)
}
func (r *requestLog) target(target, kind, user string) {
	if r == nil {
		return
	}
	r.event.Destination = safeDestination(target)
	r.event.Inbound = kind
	if len(user) <= 128 {
		r.event.Username = user
	}
}
func (r *requestLog) status(s string) {
	if r != nil {
		r.event.Status = s
	}
}
func (r *requestLog) finish() {
	if r == nil {
		return
	}
	r.event.Time = r.started.UTC()
	r.event.DurationMS = time.Since(r.started).Milliseconds()
	logging.Emit(r.event)
}
func (r *requestLog) attempt(proxy, ip, route, status string) {
	if r == nil {
		return
	}
	r.event.Attempts++
	r.event.Route = route
	if r.trace && len(r.event.Trace) < 32 {
		r.event.Trace = append(r.event.Trace, logging.Attempt{ProxyID: proxy, ExitIP: ip, Route: route, Status: status})
	}
}
func (r *requestLog) selected(c Connection) {
	if r == nil {
		return
	}
	r.event.ProxyID = c.ProxyID
	r.event.ExitIP = c.IP
	r.event.Region = c.Region
	r.event.Protocol = c.Protocol
	r.event.Service = c.Service
	if c.Behavior != "" {
		r.event.Behavior = c.Behavior
	}
	r.event.Listener = c.Listener
	if c.Service == "" {
		r.event.Service = ServiceFamily(r.event.Destination)
	}
	r.event.Route = "proxy"
	if c.Protocol == "direct" {
		r.event.Route = "direct"
	}
}
func (r *requestLog) released(c *trackedConn) {
	if r == nil {
		return
	}
	r.event.Uploaded += c.up.Load()
	r.event.Downloaded += c.down.Load()
	if ns := c.logFirstReply.Load(); ns > 0 {
		r.event.TTFBMS = max(1, time.Duration(ns).Milliseconds())
	}
	if r.event.Status == "CLOSED" || r.event.Status == "CONNECTED" {
		if c.down.Load() == 0 && c.lastTimeout.Load() {
			r.status("TIMEOUT")
		} else if c.failureReported.Load() {
			r.status("CONNECTION_FAILED")
		}
	}
}
func requestError(err error) string {
	if err == nil {
		return "CONNECTED"
	}
	var dns *net.DNSError
	var ne net.Error
	switch {
	case errors.As(err, &dns):
		return "DNS_FAILED"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "TIMEOUT"
	case errors.Is(err, context.Canceled):
		return "CANCELED"
	case strings.Contains(err.Error(), "no verified exit"):
		return "NO_HEALTHY_PROXY"
	case strings.Contains(err.Error(), "denied"), strings.Contains(err.Error(), "blocked"):
		return "BLOCKED"
	default:
		return "CONNECTION_FAILED"
	}
}

var errProxyLogAuth = errors.New("proxy authentication failed")

func LogRoutingDecision(ctx context.Context, listener, mode string, matched, direct bool) {
	if r := getRequestLog(ctx); r != nil {
		r.event.Listener = listener
		r.event.Behavior = mode
		if direct {
			r.event.Route = "direct"
		} else {
			r.event.Route = "proxy"
		}
		if matched {
			r.event.Category = "routing_rule"
		} else {
			r.event.Category = "default_policy"
		}
	}
}
