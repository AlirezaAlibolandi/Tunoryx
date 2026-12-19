package gateway

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"tunoryx/internal/engine/singbox"
	"tunoryx/internal/feed"
)

type checkBucket struct {
	second       int64
	total, first int
}

func (p *Pool) recordCheckLocked(now time.Time, first bool) {
	p.completedChecks++
	second := now.Unix()
	b := &p.checkBuckets[second%60]
	if b.second != second {
		*b = checkBucket{second: second}
	}
	b.total++
	if first {
		b.first++
	}
}

func (p *Pool) popHealthLocked(now time.Time, limit int) *entry {
	p.refreshTurn = !p.refreshTurn
	if p.refreshChecking < max(1, limit/2) && (limit > 1 || p.refreshTurn) {
		var next *entry
		for _, n := range p.nodes {
			if n.queueIndex == 0 || n.checking || n.sourceDisabled || !n.ip.IsValid() || n.failures != 0 || n.next.After(now) {
				continue
			}
			if next == nil || n.next.Before(next.next) {
				next = n
			}
		}
		if next != nil {
			return heap.Remove(&p.queue, next.queueIndex-1).(*entry)
		}
	}
	return heap.Pop(&p.queue).(*entry)
}

func (p *Pool) healthProbe(ctx context.Context, node feed.Node, endpoint string) (netip.Addr, string, bool, bool, time.Duration) {
	probes := []string{endpoint}
	if endpoint == "https://api.ipify.org" || endpoint == "https://api.ipify.org/" {
		probes = append(probes, "https://checkip.amazonaws.com")
	}
	var ip netip.Addr
	var reason string
	var inconclusive, capacity bool
	var uncertainReason string
	var latency time.Duration
	for i, probe := range probes {
		if ctx.Err() != nil {
			break
		}
		attempt := ctx
		cancel := func() {}
		if i == 0 && len(probes) > 1 {
			if deadline, ok := ctx.Deadline(); ok {
				attempt, cancel = context.WithTimeout(ctx, time.Until(deadline)*2/3)
			}
		}
		start := time.Now()
		ip, reason, inconclusive, capacity = p.probeOnce(attempt, node, probe)
		latency = time.Since(start)
		cancel()
		if inconclusive {
			uncertainReason = reason
		}
		if public(ip) || capacity || reason == "Xray executable unavailable" || reason == "Proxy server DNS lookup failed" {
			return ip, reason, inconclusive, capacity, latency
		}
	}
	if uncertainReason != "" {
		return ip, uncertainReason, true, capacity, latency
	}
	return ip, reason, inconclusive, capacity, latency
}

func (p *Pool) probeOnce(ctx context.Context, node feed.Node, endpoint string) (netip.Addr, string, bool, bool) {
	var invalid netip.Addr
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return invalid, "Invalid probe URL", true, false
	}
	server, err := p.resolveHost(ctx, node.Host)
	if err != nil {
		return invalid, "Proxy server DNS lookup failed", false, false
	}
	target, err := p.resolveHost(ctx, req.URL.Hostname())
	if err != nil {
		return invalid, "Probe DNS lookup failed", true, false
	}
	port := req.URL.Port()
	if port == "" {
		if req.URL.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		c, e := p.engine.Dial(ctx, node, server, net.JoinHostPort(target, port))
		if e == nil && c != nil {
			c = p.accountConn(ctx, c, trafficCategory(ctx, "health_check"))
		}
		return c, e
	}}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		switch {
		case errors.Is(err, singbox.ErrOutboundCapacity):
			return invalid, "Outbound capacity exhausted", true, true
		case errors.Is(err, singbox.ErrXrayUnavailable):
			return invalid, "Xray executable unavailable", true, false
		case errors.Is(err, context.DeadlineExceeded):
			return invalid, "Health check timed out", false, false
		default:
			return invalid, "Probe request failed", false, false
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return invalid, fmt.Sprintf("Probe HTTP %d", resp.StatusCode), true, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 129))
	if err != nil || len(body) > 128 {
		return invalid, "Probe returned no public IP", true, false
	}
	ip, _ := netip.ParseAddr(strings.TrimSpace(string(body)))
	if !public(ip) {
		return invalid, "Probe returned no public IP", true, false
	}
	return ip, "", false, false
}
