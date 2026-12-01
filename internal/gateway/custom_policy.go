package gateway

import (
	"container/heap"
	"context"
	"errors"
	"math"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Policy struct {
	Direct           bool `json:"-"`
	preferredRegions []string
	PersonalRoute    string          `json:"-"`
	Mode             string          `json:"mode"`
	MaxPerIP         int             `json:"maxPerIP"`
	IdleSeconds      int             `json:"idleSeconds"`
	StickyKey        string          `json:"stickyKey"`
	ReuseSeconds     int             `json:"reuseSeconds"`
	StickySeconds    int             `json:"stickySeconds"`
	MaxLatencyMS     int             `json:"maxLatencyMS"`
	MinMbps          float64         `json:"minMbps"`
	Regions          []string        `json:"regions,omitempty"`
	Protocols        []string        `json:"protocols"`
	AllowIPs         []string        `json:"allowIPs"`
	DenyIPs          []string        `json:"denyIPs"`
	Sources          []string        `json:"sources"`
	Weights          [6]int          `json:"weights"`
	AllowedIDs       map[string]bool `json:"-"`
	SourceFilters    []SourceFilter  `json:"-"`
	Scope            string          `json:"-"`
	Identity         string          `json:"-"`
}

func DefaultPolicy() Policy {
	return Policy{Mode: RoutingBalanced, MaxPerIP: 32, IdleSeconds: 900, StickySeconds: 600}
}
func (v Policy) Validate() error {
	if !ValidRoutingMode(v.Mode) || v.MaxPerIP < 1 || v.MaxPerIP > 128 || v.IdleSeconds < 30 || v.IdleSeconds > 7200 || v.StickySeconds < 10 || v.StickySeconds > 86400 || (v.StickyKey != "" && v.StickyKey != "auto" && v.StickyKey != "client" && v.StickyKey != "username") || v.ReuseSeconds < 0 || v.ReuseSeconds > 86400 || v.MaxLatencyMS < 0 || v.MaxLatencyMS > 60000 || v.MinMbps < 0 || v.MinMbps > 10000 {
		return errors.New("invalid profile limits")
	}
	for _, w := range v.Weights {
		if w < 0 || w > 100 {
			return errors.New("weights must be 0–100")
		}
	}
	if len(v.Regions) > 256 {
		return errors.New("too many country filters")
	}
	for _, region := range v.Regions {
		if !validCountry(region) {
			return errors.New("invalid country filter")
		}
	}
	for _, list := range [][]string{v.AllowIPs, v.DenyIPs} {
		if len(list) > 128 {
			return errors.New("too many IP filters")
		}
		for _, s := range list {
			if _, e := netip.ParsePrefix(s); e != nil {
				if _, e := netip.ParseAddr(s); e != nil {
					return errors.New("invalid IP filter")
				}
			}
		}
	}
	return nil
}

type policyKey struct{}

func WithPolicy(ctx context.Context, p Policy) context.Context {
	return context.WithValue(ctx, policyKey{}, p)
}
func policyFrom(ctx context.Context, mode string) Policy {
	if v, ok := ctx.Value(policyKey{}).(Policy); ok {
		return v
	}
	v := DefaultPolicy()
	v.Mode = mode
	return v
}
func matchesIP(ip netip.Addr, values []string) bool {
	for _, s := range values {
		if a, e := netip.ParseAddr(s); e == nil && a.Unmap() == ip.Unmap() {
			return true
		}
		if a, e := netip.ParsePrefix(s); e == nil && a.Contains(ip) {
			return true
		}
	}
	return false
}

type SourceFilter struct {
	IDs                 map[string]bool
	MaxLatencyMS        int
	MinMbps, MinSuccess float64
	Protocols           []string
}

func (f SourceFilter) matches(n *entry, id string) bool {
	if !f.IDs[id] {
		return false
	}
	if f.MaxLatencyMS > 0 && n.latency.Milliseconds() > int64(f.MaxLatencyMS) {
		return false
	}
	if f.MinMbps > 0 && (n.measuredRate <= 0 || time.Since(n.speedAt) >= 30*time.Minute || float64(n.measuredRate)*8/1e6 < f.MinMbps) {
		return false
	}
	if f.MinSuccess > 0 && (n.samples == 0 || n.successEWMA*100 < f.MinSuccess) {
		return false
	}
	if len(f.Protocols) > 0 {
		for _, p := range f.Protocols {
			if strings.EqualFold(p, n.node.Type) {
				return true
			}
		}
		return false
	}
	return true
}
func PersonalRoutingMode(route string) string {
	mode, ok := strings.CutPrefix(route, "mode:")
	if !ok {
		return ""
	}
	switch mode {
	case RoutingIntelligent, RoutingBalanced, RoutingFastest, RoutingLatency, RoutingReliable, RoutingSticky:
		return mode
	}
	return ""
}
func PreferredRegions(route string) []string {
	value, ok := strings.CutPrefix(route, "regions:")
	if !ok {
		return nil
	}
	regions := strings.Split(value, ",")
	if len(regions) < 2 || len(regions) > 5 {
		return nil
	}
	seen := map[string]bool{}
	for _, r := range regions {
		if len(r) != 2 || r[0] < 'A' || r[0] > 'Z' || r[1] < 'A' || r[1] > 'Z' || seen[r] {
			return nil
		}
		seen[r] = true
	}
	return regions
}
func regionRank(regions []string, region string) int {
	for i, r := range regions {
		if r == region {
			return i
		}
	}
	return -1
}
func (v Policy) eligible(n *entry, id string) bool {
	if len(v.Regions) > 0 {
		allowed := false
		observedRegion := nodeRegion(n)
		for _, region := range v.Regions {
			if observedRegion == region {
				allowed = true
				break
			}
		}
		if !allowed {
			return false
		}
	}
	if route := v.PersonalRoute; strings.HasPrefix(route, "regions:") {
		regions := v.preferredRegions
		if regions == nil {
			regions = PreferredRegions(route)
		}
		if regionRank(regions, nodeRegion(n)) < 0 {
			return false
		}
	} else if route != "" && PersonalRoutingMode(route) == "" && route != "node:"+id && route != "proto:"+n.node.Type && route != "region:"+nodeRegion(n) {
		return false
	}
	if v.SourceFilters != nil {
		ok := false
		for _, f := range v.SourceFilters {
			if f.matches(n, id) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if v.AllowedIDs != nil && !v.AllowedIDs[id] {
		return false
	}
	if v.MaxLatencyMS > 0 && n.latency.Milliseconds() > int64(v.MaxLatencyMS) {
		return false
	}
	if v.MinMbps > 0 && (n.measuredRate <= 0 || time.Since(n.speedAt) >= 30*time.Minute || float64(n.measuredRate)*8/1e6 < v.MinMbps) {
		return false
	}
	if len(v.Protocols) > 0 {
		ok := false
		for _, s := range v.Protocols {
			if strings.EqualFold(s, n.node.Type) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return (len(v.AllowIPs) == 0 || matchesIP(n.ip, v.AllowIPs)) && !matchesIP(n.ip, v.DenyIPs)
}
func (v Policy) cost(n *entry, now time.Time, load int) float64 {
	sum := 0
	for _, w := range v.Weights {
		sum += w
	}
	if sum == 0 {
		return n.routeCost(now)
	}
	speed := 0.5
	if n.measuredRate > 0 && now.Sub(n.speedAt) < 30*time.Minute {
		speed = 1 / (1 + float64(n.measuredRate)*8/1e6/10)
	}
	reliability := 0.5
	if n.samples > 0 {
		reliability = 1 - n.successEWMA
	}
	latency := float64(n.latency) / float64(time.Second)
	latency = latency / (1 + latency)
	stability := 0.5
	if n.latencyJitter > 0 {
		j := float64(n.latencyJitter) / float64(time.Second)
		stability = j / (1 + j)
	} else if n.checkSamples > 1 {
		stability = 0
	}
	values := []float64{speed, latency, reliability, stability, math.Min(1, float64(load)/float64(v.MaxPerIP)), 1 / (1 + now.Sub(n.verified).Seconds()/60)}
	values[5] = 1 - values[5]
	cost := 0.0
	for i, w := range v.Weights {
		cost += float64(w) * values[i]
	}
	return 0.01 + cost/float64(sum)
}

type HealthSettings struct {
	ProbeURL          string `json:"probeURL"`
	MaximumLatencyMS  int    `json:"maximumLatencyMS"`
	PassiveThreshold  int    `json:"passiveThreshold"`
	IntervalSeconds   int    `json:"intervalSeconds"`
	TimeoutSeconds    int    `json:"timeoutSeconds"`
	DialSeconds       int    `json:"dialSeconds"`
	Attempts          int    `json:"attempts"`
	MaxBackoffSeconds int    `json:"maxBackoffSeconds"`
	Passive           bool   `json:"passive"`
	AutoSpeed         bool   `json:"autoSpeed"`
}

func DefaultHealth() HealthSettings {
	return HealthSettings{IntervalSeconds: 300, TimeoutSeconds: 15, DialSeconds: 9, Attempts: 4, MaxBackoffSeconds: 3600, Passive: true, AutoSpeed: true, PassiveThreshold: 1}
}

type ResourceSettings struct {
	DailyTestMiB  int64  `json:"dailyTestMiB"`
	CacheCapacity int    `json:"cacheCapacity"`
	CPUPercent    int    `json:"cpuPercent"`
	Mode          string `json:"mode"`
	Workers       int    `json:"workers"`
	BudgetPercent int    `json:"budgetPercent"`
	CapacityMbps  int    `json:"capacityMbps"`
	Paused        bool   `json:"paused"`
}

func DefaultResources(workers int) ResourceSettings {
	return ResourceSettings{Mode: "auto", Workers: workers, BudgetPercent: 15, CacheCapacity: 128, CPUPercent: 100}
}
func (p *Pool) Configure(h HealthSettings, r ResourceSettings) {
	p.mu.Lock()
	old := p.healthLocked()
	p.health = h
	p.resources = r
	p.maximum = r.Workers
	p.limit = min(max(1, p.limit), p.maximum)
	if old.IntervalSeconds != h.IntervalSeconds {
		for _, n := range p.nodes {
			if n.ip.IsValid() && !n.checking {
				n.next = n.verified.Add(time.Duration(h.IntervalSeconds) * time.Second)
			}
		}
		heap.Init(&p.queue)
	}
	if old.ProbeURL != h.ProbeURL {
		p.checkpointDirty = true
		for _, n := range p.nodes {
			n.generation++
			n.suspect = true
			n.restoredUntil = time.Time{}
			n.next = time.Now()
		}
		heap.Init(&p.queue)
	}
	p.mu.Unlock()
	if cache, ok := p.engine.(interface{ SetCacheCapacity(int) }); ok && r.CacheCapacity > 0 {
		cache.SetCacheCapacity(r.CacheCapacity)
	}
}
func (p *Pool) healthLocked() HealthSettings {
	if p.health.IntervalSeconds == 0 {
		return DefaultHealth()
	}
	return p.health
}
func (p *Pool) resourceLocked() ResourceSettings {
	if p.resources.Workers == 0 {
		return DefaultResources(p.maximum)
	}
	return p.resources
}
func (p *Pool) freshLocked(n *entry) bool {
	return !n.sourceDisabled && !n.suspect && n.failures == 0 && n.ip.IsValid() && (p.healthLocked().MaximumLatencyMS == 0 || n.latency.Milliseconds() <= int64(p.healthLocked().MaximumLatencyMS)) && ((!n.restoredUntil.IsZero() && time.Now().Before(n.restoredUntil)) || (n.restoredUntil.IsZero() && time.Since(n.verified) < time.Duration(2*p.healthLocked().IntervalSeconds)*time.Second))
}
func (p *Pool) Diagnostic(ctx context.Context, target string, policy Policy) (string, time.Duration, error) {
	start := time.Now()
	c, done, e := p.Connect(WithPolicy(WithTrafficCategory(ctx, "diagnostics"), policy), target)
	if e != nil {
		return "", time.Since(start), e
	}
	defer done()
	defer c.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, a := range p.connections {
		if a.conn == c {
			return a.IP, time.Since(start), nil
		}
	}
	return "", time.Since(start), nil
}
func (p *Pool) DiagnosticDNS(ctx context.Context, host string) (string, error) {
	return p.resolveHost(ctx, host)
}
func ValidTarget(target string) bool {
	host, port, e := net.SplitHostPort(target)
	n, pe := strconv.Atoi(port)
	return e == nil && pe == nil && host != "" && n > 0 && n <= 65535
}

func ClientAddress(ctx context.Context) string {
	v, _ := ctx.Value(connectionKey{}).(connectionMeta)
	return v.Client
}

func (p *Pool) ProbeURL() string { p.mu.Lock(); defer p.mu.Unlock(); return p.probeLocked() }
func (p *Pool) probeLocked() string {
	if u := p.healthLocked().ProbeURL; u != "" {
		return u
	}
	return p.probe
}
func ValidProbeURL(s string) bool {
	u, e := url.Parse(s)
	return e == nil && ValidSpeedURL(s) && u.User == nil && u.Fragment == ""
}

type DiagnosticResult struct {
	IP        string `json:"ip,omitempty"`
	ElapsedMS int64  `json:"elapsedMs"`
	Error     string `json:"error,omitempty"`
}

func (p *Pool) DiagnosticBatch(ctx context.Context, target string, policy Policy, count int) []DiagnosticResult {
	count = max(1, min(8, count))
	results := make([]DiagnosticResult, count)
	type held struct {
		c       net.Conn
		release func()
	}
	connections := make([]held, count)
	var wg sync.WaitGroup
	for i := range count {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			c, release, e := p.Connect(WithPolicy(WithTrafficCategory(ctx, "diagnostics"), policy), target)
			results[i].ElapsedMS = time.Since(start).Milliseconds()
			if e != nil {
				results[i].Error = e.Error()
				return
			}
			connections[i] = held{c, release}
			p.mu.Lock()
			for _, a := range p.connections {
				if a.conn == c {
					results[i].IP = a.IP
					break
				}
			}
			p.mu.Unlock()
		}()
	}
	wg.Wait()
	for _, c := range connections {
		if c.c != nil {
			c.c.Close()
			c.release()
		}
	}
	return results
}

func WithConnectionIdentity(ctx context.Context, listener, username string) context.Context {
	v, _ := ctx.Value(connectionKey{}).(connectionMeta)
	v.Listener = listener
	v.Username = username
	return context.WithValue(ctx, connectionKey{}, v)
}
