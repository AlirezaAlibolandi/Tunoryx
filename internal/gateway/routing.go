package gateway

import (
	"context"
	"math"
	"math/rand/v2"
	"net"
	"net/netip"
	"time"
)

const (
	RoutingUnique           = "unique"
	RoutingBalanced         = "balanced"
	RoutingSticky           = "sticky"
	RoutingFastest          = "fastest"
	RoutingRotate           = "rotate"
	RoutingShared           = "shared"
	RoutingLatency          = "latency"
	RoutingReliable         = "reliable"
	RoutingLeastConnections = "least-connections"
	RoutingRandom           = "random"
	RoutingWeightedRandom   = "weighted-random"
)

func ValidRoutingMode(mode string) bool {
	switch mode {
	case RoutingIntelligent, RoutingUnique, RoutingBalanced, RoutingSticky, RoutingFastest, RoutingRotate, RoutingShared, RoutingLatency, RoutingReliable, RoutingLeastConnections, RoutingRandom, RoutingWeightedRandom:
		return true
	}
	return false
}
func (p *Pool) SetRoutingMode(mode string) bool {
	if !ValidRoutingMode(mode) {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.routingMode = mode
	return true
}
func (p *Pool) RoutingMode() string { p.mu.Lock(); defer p.mu.Unlock(); return p.modeLocked() }
func (p *Pool) modeLocked() string {
	if p.routingMode == "" {
		return RoutingUnique
	}
	return p.routingMode
}

type stickyExit struct {
	ip    netip.Addr
	until time.Time
}

func clientKey(ctx context.Context) string {
	meta, _ := ctx.Value(connectionKey{}).(connectionMeta)
	host, _, err := net.SplitHostPort(meta.Client)
	if err != nil {
		return meta.Client
	}
	return host
}
func (p *Pool) selectConnectionLocked(ctx context.Context, id, target string, excluded map[*entry]bool) (*entry, netip.Addr) {
	policy := policyFrom(ctx, p.modeLocked())
	mode := policy.Mode
	p.expireLocked()
	now := time.Now()
	auto := autoRoute(ctx, policy, target, id)
	if !p.autoCapacityLocked(auto, now) {
		return nil, netip.Addr{}
	}
	pin := p.currentAutoPinLocked(auto, now)
	key := clientKey(ctx)
	if policy.Identity != "" && policy.StickyKey != "client" {
		key = policy.Identity
	}
	if key != "" && policy.Scope != "" {
		key = policy.Scope + "|" + key
	}
	sticky := p.sticky[key]
	var best *entry
	var bestScore float64
	var bestPreferred bool
	var bestPinnedNode bool
	var bestCooling bool
	var bestReady bool
	serviceEnabled := p.serviceEnabledLocked(auto.Family)
	regions := PreferredRegions(policy.PersonalRoute)
	policy.preferredRegions = regions
	bestRank := 0
	if id != "" {
		if _, ok := p.leases[id]; !ok {
			return nil, netip.Addr{}
		}
	}
	for nodeID, n := range p.nodes {
		if auto.Protected && (!n.restoredUntil.IsZero() || (pin != nil && n.ip != pin.IP)) {
			continue
		}
		if excluded[n] || ((mode == RoutingUnique || id != "") && !n.restoredUntil.IsZero()) || !p.freshLocked(n) || !policy.eligible(n, nodeID) || p.claims[n.ip] != id || p.exclusive[n.ip] || p.ipUses[n.ip] >= policy.MaxPerIP || ((mode == RoutingUnique || id != "") && p.busy[n.ip]) || (p.busy[n.ip] && p.ipUses[n.ip] == 0) || n.targetBlocked(target, now) || (policy.ReuseSeconds > 0 && p.ipUses[n.ip] == 0 && now.Sub(p.ipHistory[n.ip].released) < time.Duration(policy.ReuseSeconds)*time.Second) {
			continue
		}
		sample, ready := serviceResult{}, false
		if serviceEnabled {
			sample, ready = p.serviceReadyLocked(n, auto.Family, now)
		}
		if serviceEnabled && p.serviceSettings.Strict && !ready {
			continue
		}
		preferred := mode == RoutingSticky && key != "" && sticky.until.After(now) && sticky.ip == n.ip
		score := policy.cost(n, now, p.ipUses[n.ip])
		switch mode {
		case RoutingIntelligent:
			if auto.Family != "" {
				score = p.intelligentCostLocked(auto, policy, n, now, nodeID)
				if ready {
					delay := float64(sample.LatencyMS)
					score += .25 * delay / (delay + 1000)
				}
			}
		case RoutingBalanced, RoutingSticky:
			score *= 1 + float64(p.ipUses[n.ip])*0.35
		case RoutingRotate:
			score = float64(p.ipHistory[n.ip].sequence)
		case RoutingShared:
			score *= 1 + float64(p.ipUses[n.ip])*0.1
		case RoutingLatency:
			score = float64(n.latency)
		case RoutingReliable:
			score = 1.0
			if n.samples > 0 {
				score = 1 - n.successEWMA
			}
			score += float64(n.latency) / float64(time.Hour)
		case RoutingLeastConnections:
			score = float64(p.ipUses[n.ip]) + math.Min(0.99, float64(n.latency)/float64(time.Minute))
		case RoutingRandom:
			score = rand.Float64()
		case RoutingWeightedRandom:
			score = -math.Log(max(1e-12, rand.Float64())) * max(1e-12, score)
		}
		rank := 0
		if len(regions) > 0 {
			rank = regionRank(regions, nodeRegion(n))
		}
		cooling := auto.Family != "" && now.Before(p.autoDestinations[destinationKey{Node: nodeID, Target: auto.destination, IP: n.ip}].RetryAfter)
		pinnedNode := pin != nil && nodeID == pin.Node
		if best == nil || (ready && !bestReady) || (ready == bestReady && ((!cooling && bestCooling) || (cooling == bestCooling && (rank < bestRank || (rank == bestRank && ((pinnedNode && !bestPinnedNode) || (pinnedNode == bestPinnedNode && ((preferred && !bestPreferred) || (preferred == bestPreferred && score < bestScore))))))))) {
			bestReady = ready
			bestCooling = cooling
			bestPinnedNode = pinnedNode
			best, bestScore, bestPreferred, bestRank = n, score, preferred, rank
		}
	}
	if best == nil {
		return nil, netip.Addr{}
	}
	p.sequence++
	best.lastSelected = p.sequence
	if p.ipHistory == nil {
		p.ipHistory = map[netip.Addr]ipHistory{}
	}
	h := p.ipHistory[best.ip]
	h.sequence = p.sequence
	h.selected = now
	p.ipHistory[best.ip] = h
	if mode == RoutingUnique || id != "" {
		if p.exclusive == nil {
			p.exclusive = map[netip.Addr]bool{}
		}
		p.exclusive[best.ip] = true
	}
	p.addUseLocked(best, best.ip)
	p.rememberStickyLocked(ctx, best.ip)
	return best, best.ip
}
func (p *Pool) rememberStickyLocked(ctx context.Context, ip netip.Addr) {
	policy := policyFrom(ctx, p.modeLocked())
	if policy.Mode != RoutingSticky {
		return
	}
	key := clientKey(ctx)
	if policy.Identity != "" && policy.StickyKey != "client" {
		key = policy.Identity
	}
	if key != "" && policy.Scope != "" {
		key = policy.Scope + "|" + key
	}
	if key == "" {
		return
	}
	if p.sticky == nil {
		p.sticky = map[string]stickyExit{}
	}
	now := time.Now()
	if len(p.sticky) >= 1024 {
		for k, v := range p.sticky {
			if !v.until.After(now) {
				delete(p.sticky, k)
			}
		}
		if len(p.sticky) >= 1024 {
			for k := range p.sticky {
				delete(p.sticky, k)
				break
			}
		}
	}
	if old := p.sticky[key]; old.ip == ip && old.until.After(now) {
		return
	}
	p.sticky[key] = stickyExit{ip, now.Add(time.Duration(policy.StickySeconds) * time.Second)}
}
func (p *Pool) addUseLocked(n *entry, ip netip.Addr) {
	if p.ipUses == nil {
		p.ipUses = map[netip.Addr]int{}
	}
	p.ipUses[ip]++
	p.busy[ip] = true
	n.uses++
	n.inUse = true
}
func (p *Pool) releaseUseLocked(n *entry, ip netip.Addr) {
	if p.ipUses[ip] <= 1 {
		delete(p.ipUses, ip)
		delete(p.busy, ip)
		delete(p.exclusive, ip)
		if p.ipHistory == nil {
			p.ipHistory = map[netip.Addr]ipHistory{}
		}
		h := p.ipHistory[ip]
		h.released = time.Now()
		p.ipHistory[ip] = h
	} else {
		p.ipUses[ip]--
	}
	if n.uses > 0 {
		n.uses--
	}
	n.inUse = n.uses > 0
}
func (n *entry) routeCost(now time.Time) float64 {
	cost := float64(max(n.latency, time.Nanosecond))
	if n.measuredRate > 0 && now.Sub(n.speedAt) < 30*time.Minute {
		cost /= 1 + min(4.0, float64(n.measuredRate)/(512*1024))
	}
	if n.samples > 0 {
		cost *= 1 + 3*(1-n.successEWMA)
	}
	return cost
}
func (n *entry) recordOutcome(ok bool) {
	v := 0.0
	if ok {
		v = 1
	}
	if n.samples == 0 {
		n.successEWMA = v
	} else {
		n.successEWMA = 0.8*n.successEWMA + 0.2*v
	}
	n.samples++
}
func (n *entry) targetBlocked(target string, now time.Time) bool {
	return target != "" && (now.Before(n.targetFailures[target]) || (n.failedTarget == target && now.Before(n.retryTargetAfter)))
}
func (n *entry) blockTarget(target string, now time.Time) {
	if target == "" {
		return
	}
	if n.targetFailures == nil {
		n.targetFailures = map[string]time.Time{}
	}
	for k, v := range n.targetFailures {
		if !v.After(now) {
			delete(n.targetFailures, k)
		}
	}
	if len(n.targetFailures) >= 8 {
		for k := range n.targetFailures {
			delete(n.targetFailures, k)
			break
		}
	}
	n.targetFailures[target] = now.Add(2 * time.Minute)
}

type ipHistory struct {
	sequence           uint64
	selected, released time.Time
}

func (p *Pool) pruneIPHistoryLocked(now time.Time) {
	if now.Sub(p.lastHistorySweep) < time.Minute {
		return
	}
	p.lastHistorySweep = now
	for ip, h := range p.ipHistory {
		if p.ipUses[ip] == 0 && now.Sub(h.selected) > 24*time.Hour && now.Sub(h.released) > 24*time.Hour {
			delete(p.ipHistory, ip)
		}
	}
}
