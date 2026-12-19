package gateway

import (
	"encoding/hex"
	"math"
	"net/netip"
	"time"
)

const (
	destinationLimit = 32768
	destinationTTL   = 24 * time.Hour
	autoRateTTL      = 45 * time.Minute
)

type destinationKey struct {
	Node, Target string
	IP           netip.Addr
}
type destinationEvidence struct {
	Last, RetryAfter  time.Time
	Score             float64
	Samples, Failures int
	TTFB              time.Duration
}
type destinationRecord struct {
	destinationKey
	destinationEvidence
}
type autoRate struct {
	Rate    float64
	Last    time.Time
	Samples int
}

func (n *entry) recordAutoRate(family string, rate float64, now time.Time) {
	if rate <= 0 || math.IsInf(rate, 0) || math.IsNaN(rate) {
		return
	}
	if n.autoRates == nil {
		n.autoRates = make(map[string]autoRate)
	}
	v := n.autoRates[family]
	if now.Sub(v.Last) >= autoRateTTL {
		v = autoRate{}
	}
	if v.Samples == 0 && len(n.autoRates) >= 16 {
		var oldest string
		var age time.Time
		for k, x := range n.autoRates {
			if oldest == "" || x.Last.Before(age) {
				oldest, age = k, x.Last
			}
		}
		delete(n.autoRates, oldest)
	}
	if v.Samples == 0 {
		v.Rate = rate
	} else {
		v.Rate = .55*v.Rate + .45*rate
	}
	v.Samples = min(v.Samples+1, 1000000)
	v.Last = now
	n.autoRates[family] = v
}

func (p *Pool) recordRouteFailure(r intelligentRoute, n *entry, generation uint64, ip netip.Addr, target string) {
	if r.Family == "" {
		p.markSuspectForTarget(n, generation, target)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.healthLocked().Passive || n.generation != generation || n.ip != ip || !p.freshLocked(n) {
		return
	}
	now := time.Now()
	p.recordDestinationLocked(r, n.node.Key(), ip, now, false, 0)
	p.invalidateServiceLocked(n, r.Family)
	if !n.checking && n.next.After(now.Add(15*time.Second)) {
		n.next = now.Add(15 * time.Second)
		p.enqueueLocked(n)
	}
}

func (p *Pool) recordDestinationLocked(r intelligentRoute, id string, ip netip.Addr, now time.Time, ok bool, delay time.Duration) {
	if r.destination == "" || !p.healthLocked().Passive {
		return
	}
	key := destinationKey{Node: id, Target: r.destination, IP: ip}
	v := p.autoDestinations[key]
	if now.Sub(v.Last) >= destinationTTL {
		v = destinationEvidence{}
	}
	if v.Samples == 0 && len(p.autoDestinations) >= destinationLimit {
		p.pruneAutoLocked(now)
		if len(p.autoDestinations) >= destinationLimit {
			var oldest destinationKey
			var last time.Time
			count := 0
			for k, observation := range p.autoDestinations {
				if count == 0 || observation.Last.Before(last) {
					oldest, last = k, observation.Last
				}
				count++
				if count == 32 {
					break
				}
			}
			delete(p.autoDestinations, oldest)
		}
	}
	if p.autoDestinations == nil {
		p.autoDestinations = make(map[destinationKey]destinationEvidence)
	}
	sample := 0.0
	if ok {
		sample = 1
		v.Failures = 0
		v.RetryAfter = time.Time{}
		if delay > 0 && delay <= time.Minute {
			if v.TTFB == 0 {
				v.TTFB = delay
			} else {
				v.TTFB = (3*v.TTFB + delay) / 4
			}
		}
	} else {
		v.Failures = min(5, v.Failures+1)
		v.RetryAfter = now.Add(min(2*time.Minute, 15*time.Second*time.Duration(1<<(v.Failures-1))))
	}
	if v.Samples == 0 {
		v.Score = sample
	} else {
		v.Score = .7*v.Score + .3*sample
	}
	v.Samples = min(v.Samples+1, 1000000)
	v.Last = now
	p.autoDestinations[key] = v
	p.checkpointDirty = true
}

func (p *Pool) snapshotDestinationsLocked(saved *healthCheckpoint, now time.Time) {
	for key, v := range p.autoDestinations {
		if now.Sub(v.Last) < destinationTTL && p.nodes[key.Node] != nil {
			saved.Destinations = append(saved.Destinations, destinationRecord{key, v})
		}
	}
}
func (p *Pool) restoreDestinationsLocked(saved healthCheckpoint, now time.Time) {
	p.autoDestinations = make(map[destinationKey]destinationEvidence)
	for _, v := range saved.Destinations {
		if len(p.autoDestinations) >= destinationLimit {
			break
		}
		if p.nodes[v.Node] == nil || !public(v.IP) || len(v.Target) != 64 || v.Last.IsZero() || v.Last.After(now) || now.Sub(v.Last) >= destinationTTL || v.RetryAfter.After(now.Add(2*time.Minute)) || v.Samples < 1 || v.Samples > 1000000 || v.Failures < 0 || v.Failures > 5 || v.Score < 0 || v.Score > 1 || math.IsNaN(v.Score) || v.TTFB < 0 || v.TTFB > time.Minute {
			continue
		}
		if _, err := hex.DecodeString(v.Target); err != nil {
			continue
		}
		p.autoDestinations[v.destinationKey] = v.destinationEvidence
	}
}
