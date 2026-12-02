package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"net"
	"net/netip"
	"strings"
	"time"
)

const (
	RoutingIntelligent = "intelligent"
	autoPinIdle        = 24 * time.Hour
	autoEvidenceTTL    = 7 * 24 * time.Hour
	autoPinLimit       = 8192
	autoEvidenceLimit  = 32768
)

type serviceBehavior struct {
	Family, Behavior string
	Protected        bool
}
type intelligentRoute struct {
	serviceBehavior
	key         string
	region      string
	destination string
}
type intelligentRouteKey struct{}

func autoRoute(ctx context.Context, policy Policy, target, lease string) intelligentRoute {
	if policy.Mode != RoutingIntelligent || lease != "" || IsPortalDiagnostic(ctx) {
		return intelligentRoute{}
	}
	result := intelligentRoute{serviceBehavior: classifyService(target)}
	h := sha256.Sum256([]byte(strings.ToLower(strings.TrimSuffix(target, "."))))
	result.destination = hex.EncodeToString(h[:])
	if !result.Protected {
		return result
	}
	meta, _ := ctx.Value(connectionKey{}).(connectionMeta)
	identity, kind := clientKey(ctx), "ip"
	if address, err := netip.ParseAddr(identity); err == nil {
		identity = address.WithZone("").Unmap().String()
	}
	if policy.StickyKey != "client" {
		if policy.Identity != "" {
			identity, kind = policy.Identity, "user"
		} else if meta.Username != "" {
			identity, kind = meta.Username, "user"
		}
	}
	if identity == "" {
		return result
	}
	family := result.Family
	if family == "remote-access" || family == "authentication" {
		host, _, _ := net.SplitHostPort(target)
		family += ":" + strings.ToLower(strings.TrimSuffix(host, "."))
	}
	routeScope := policy.PersonalRoute
	if routeScope == "mode:"+RoutingIntelligent {
		routeScope = ""
	}
	raw, _ := json.Marshal([]string{meta.Listener, policy.Scope, routeScope, kind, identity, family})
	hash := sha256.Sum256(raw)
	result.key = hex.EncodeToString(hash[:])
	return result
}

type autoPin struct {
	IP        netip.Addr
	Node      string
	Last      time.Time
	active    int
	confirmed bool
}
type autoEvidenceKey struct {
	IP     netip.Addr
	Family string
	Region string
}
type autoEvidence struct {
	Last    time.Time
	Score   float64
	Samples int
}
type autoEvidenceRecord struct {
	IP      netip.Addr
	Family  string
	Region  string `json:",omitempty"`
	Last    time.Time
	Score   float64
	Samples int
}

func (p *Pool) currentAutoPinLocked(r intelligentRoute, now time.Time) *autoPin {
	pin := p.autoPins[r.key]
	if pin != nil && pin.active == 0 && now.Sub(pin.Last) >= autoPinIdle {
		delete(p.autoPins, r.key)
		p.checkpointDirty = true
		return nil
	}
	return pin
}
func (p *Pool) autoCapacityLocked(r intelligentRoute, now time.Time) bool {
	if !r.Protected {
		return true
	}
	if r.key == "" {
		return false
	}
	if p.currentAutoPinLocked(r, now) != nil {
		return true
	}
	if len(p.autoPins) < autoPinLimit {
		return true
	}
	p.pruneAutoLocked(now)
	return len(p.autoPins) < autoPinLimit
}
func (p *Pool) reserveAutoLocked(r intelligentRoute, ip netip.Addr, node string) {
	if !r.Protected {
		return
	}
	if p.autoPins == nil {
		p.autoPins = map[string]*autoPin{}
	}
	pin := p.autoPins[r.key]
	if pin == nil {
		pin = &autoPin{IP: ip, Node: node, Last: time.Now()}
		p.autoPins[r.key] = pin
	}
	pin.active++
}
func (p *Pool) confirmAutoLocked(r intelligentRoute, ip netip.Addr, node string) {
	if !r.Protected {
		return
	}
	if pin := p.autoPins[r.key]; pin != nil && pin.IP == ip {
		pin.confirmed = true
		pin.Node = node
		pin.Last = time.Now()
		p.checkpointDirty = true
	}
}
func (p *Pool) releaseAutoLocked(r intelligentRoute, ip netip.Addr) {
	if !r.Protected {
		return
	}
	pin := p.autoPins[r.key]
	if pin == nil || pin.IP != ip || pin.active == 0 {
		return
	}
	pin.active--
	if pin.active == 0 {
		if !pin.confirmed {
			delete(p.autoPins, r.key)
			return
		}
		pin.Last = time.Now()
		p.checkpointDirty = true
	}
}
func (p *Pool) recordServiceLocked(r intelligentRoute, ip netip.Addr, ok bool) {
	if r.Family == "" || r.Family == "general" || !ip.IsValid() || !p.healthLocked().Passive {
		return
	}
	now := time.Now()
	p.updateAutoEvidenceLocked(autoEvidenceKey{IP: ip, Family: r.Family}, now, ok)
	if validCountry(r.region) {
		p.updateAutoEvidenceLocked(autoEvidenceKey{Family: r.Family, Region: r.region}, now, ok)
	}
}
func (p *Pool) updateAutoEvidenceLocked(key autoEvidenceKey, now time.Time, ok bool) {
	v := p.autoEvidence[key]
	if v.Samples == 0 && len(p.autoEvidence) >= autoEvidenceLimit {
		p.pruneAutoLocked(now)
		if len(p.autoEvidence) >= autoEvidenceLimit {
			return
		}
	}
	if p.autoEvidence == nil {
		p.autoEvidence = map[autoEvidenceKey]autoEvidence{}
	}
	if now.Sub(v.Last) >= autoEvidenceTTL {
		v = autoEvidence{}
	}
	value := 0.0
	if ok {
		value = 1
	}
	if v.Samples == 0 {
		v.Score = value
	} else {
		v.Score = .8*v.Score + .2*value
	}
	v.Samples = min(v.Samples+1, 1000000)
	v.Last = now
	p.autoEvidence[key] = v
	p.checkpointDirty = true
}
func (p *Pool) intelligentCostLocked(r intelligentRoute, policy Policy, n *entry, now time.Time, nodeID string) float64 {
	load := math.Min(1, float64(p.ipUses[n.ip])/float64(max(1, policy.MaxPerIP)))
	latency := float64(max(n.latency, time.Millisecond)) / float64(300*time.Millisecond)
	latency /= 1 + latency
	reliability := .5
	if n.samples > 0 {
		reliability = 1 - n.successEWMA
	}
	speed := .65
	if n.measuredRate > 0 && now.Sub(n.speedAt) < 30*time.Minute {
		speed = 1 / (1 + float64(n.measuredRate)*8/1e6/10)
	}
	if v := n.autoRates[r.Family]; v.Rate > 0 && now.Sub(v.Last) < autoRateTTL {
		measured := 1 / (1 + v.Rate/float64(1024*1024))
		confidence := math.Min(.9, .45+.15*float64(v.Samples))
		speed = speed*(1-confidence) + measured*confidence
	}
	jitter := .5
	if n.checkSamples > 1 {
		j := float64(n.latencyJitter) / float64(time.Second)
		jitter = j / (1 + j)
	}
	evidence := .5
	if v := p.autoEvidence[autoEvidenceKey{Family: r.Family, Region: nodeRegion(n)}]; v.Samples > 0 && now.Sub(v.Last) < autoEvidenceTTL {
		confidence := .3 * math.Min(1, float64(v.Samples)/20)
		evidence = .5*(1-confidence) + (1-v.Score)*confidence
	}
	if v := p.autoEvidence[autoEvidenceKey{IP: n.ip, Family: r.Family}]; v.Samples > 0 && now.Sub(v.Last) < autoEvidenceTTL {
		confidence := math.Min(.85, float64(v.Samples)/15)
		evidence = evidence*(1-confidence) + (1-v.Score)*confidence
	}
	cost := 0.0
	switch r.Behavior {
	case "protected":
		cost = .25*evidence + .25*reliability + .30*latency + .1*jitter + .05*speed + .05*load
	case "throughput":
		cost = .65*speed + .10*evidence + .08*reliability + .10*latency + .07*load
	case "latency":
		cost = .45*latency + .2*jitter + .2*evidence + .1*reliability + .05*load
	case "reliable":
		cost = .4*reliability + .3*evidence + .15*latency + .1*jitter + .05*load
	default:
		cost = .25*speed + .25*latency + .2*reliability + .1*jitter + .1*evidence + .1*load
	}
	if n.latency > 1200*time.Millisecond {
		cost += .25 * math.Min(2, float64(n.latency-1200*time.Millisecond)/float64(time.Second))
	}
	if v, ok := p.autoDestinations[destinationKey{Node: nodeID, Target: r.destination, IP: n.ip}]; ok && now.Sub(v.Last) < destinationTTL {
		confidence := math.Min(1, float64(v.Samples)/5)
		cost += confidence * (.35*(1-v.Score) - .08*v.Score)
		if v.TTFB > 0 {
			cost += .12 * float64(v.TTFB) / float64(v.TTFB+time.Second)
		}
	}
	for _, weight := range policy.Weights {
		if weight > 0 {
			return .8*cost + .2*policy.cost(n, now, p.ipUses[n.ip])
		}
	}
	return cost
}

func (p *Pool) snapshotAutoLocked(saved *healthCheckpoint, now time.Time) {
	saved.AutoPins = make(map[string]autoPin)
	for key, pin := range p.autoPins {
		if !pin.confirmed || (pin.active == 0 && now.Sub(pin.Last) >= autoPinIdle) {
			continue
		}
		value := *pin
		if pin.active > 0 {
			value.Last = now
		}
		saved.AutoPins[key] = value
	}
	for key, v := range p.autoEvidence {
		if now.Sub(v.Last) >= autoEvidenceTTL {
			continue
		}
		saved.AutoEvidence = append(saved.AutoEvidence, autoEvidenceRecord{IP: key.IP, Family: key.Family, Region: key.Region, Last: v.Last, Score: v.Score, Samples: v.Samples})
	}
}
func (p *Pool) restoreAutoLocked(saved healthCheckpoint, now time.Time) {
	p.autoPins = make(map[string]*autoPin)
	for key, pin := range saved.AutoPins {
		if len(p.autoPins) >= autoPinLimit {
			break
		}
		if len(key) != 64 || len(pin.Node) != 64 || !public(pin.IP) || pin.Last.IsZero() || pin.Last.After(now) || now.Sub(pin.Last) >= autoPinIdle {
			continue
		}
		if _, err := hex.DecodeString(key); err != nil {
			continue
		}
		if _, err := hex.DecodeString(pin.Node); err != nil {
			continue
		}
		pin.IP = pin.IP.Unmap()
		pin.active = 0
		pin.confirmed = true
		value := pin
		p.autoPins[key] = &value
	}
	p.autoEvidence = make(map[autoEvidenceKey]autoEvidence)
	for _, v := range saved.AutoEvidence {
		if len(p.autoEvidence) >= autoEvidenceLimit {
			break
		}
		if !knownServiceFamily(v.Family) || v.Last.IsZero() || v.Last.After(now) || now.Sub(v.Last) >= autoEvidenceTTL || v.Score < 0 || v.Score > 1 || math.IsNaN(v.Score) || v.Samples < 1 || v.Samples > 1000000 {
			continue
		}
		if v.Region != "" {
			if !validCountry(v.Region) || v.IP.IsValid() {
				continue
			}
		} else if !public(v.IP) {
			continue
		}
		p.autoEvidence[autoEvidenceKey{IP: v.IP.Unmap(), Family: v.Family, Region: v.Region}] = autoEvidence{Last: v.Last, Score: v.Score, Samples: v.Samples}
	}
}

func (p *Pool) pruneAutoLocked(now time.Time) {
	if now.Sub(p.lastAutoSweep) < time.Minute {
		return
	}
	p.lastAutoSweep = now
	for k, v := range p.autoDestinations {
		if now.Sub(v.Last) >= destinationTTL {
			delete(p.autoDestinations, k)
			p.checkpointDirty = true
		}
	}
	for key, pin := range p.autoPins {
		if pin.active == 0 && now.Sub(pin.Last) >= autoPinIdle {
			delete(p.autoPins, key)
			p.checkpointDirty = true
		}
	}
	for key, v := range p.autoEvidence {
		if now.Sub(v.Last) >= autoEvidenceTTL {
			delete(p.autoEvidence, key)
			p.checkpointDirty = true
		}
	}
}
