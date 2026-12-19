package gateway

import (
	"container/heap"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"time"
)

const checkpointMaxAge = 24 * time.Hour
const checkpointGrace = 5 * time.Minute

type healthRecord struct {
	LastCheckAt                                      time.Time
	LastCheckReason                                  string
	Inconclusive                                     bool
	Engine                                           string
	Country                                          exitCountry
	IP                                               netip.Addr
	Verified, Next, SpeedAt                          time.Time
	Latency, Jitter                                  time.Duration
	Failures, CheckSamples, Samples, PassiveFailures int
	Suspect                                          bool
	SuccessEWMA                                      float64
	MeasuredRate, SpeedBytes                         int64
}

type healthCheckpoint struct {
	ServicePools map[string]map[string]serviceResult `json:"servicePools,omitempty"`
	Version      int
	Probe        string
	Nodes        map[string]healthRecord
	AutoPins     map[string]autoPin   `json:"autoPins,omitempty"`
	AutoEvidence []autoEvidenceRecord `json:"autoEvidence,omitempty"`
	Destinations []destinationRecord  `json:"destinations,omitempty"`
}

func (p *Pool) RestoreHealth(path string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.checkpointPath = path
	p.checkpointDirty = false
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	var saved healthCheckpoint
	dec := json.NewDecoder(io.LimitReader(f, 128<<20))
	if err := dec.Decode(&saved); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF || saved.Version != 1 {
		return errors.New("invalid health checkpoint")
	}
	p.restoreAutoLocked(saved, time.Now())
	p.restoreDestinationsLocked(saved, time.Now())
	if saved.Probe != p.probeLocked() {
		return nil
	}
	now := time.Now()
	for id, r := range saved.Nodes {
		n := p.nodes[id]
		if n == nil || r.Engine != "" && r.Engine != n.node.Engine() {
			continue
		}
		if r.Failures < 0 || r.Failures > 1000000 || r.Latency < 0 || r.Jitter < 0 || r.Samples < 0 || r.CheckSamples < 0 || r.PassiveFailures < 0 || r.SuccessEWMA < 0 || r.SuccessEWMA > 1 {
			continue
		}
		n.failures, n.suspect = r.Failures, r.Suspect
		if !r.LastCheckAt.After(now) {
			n.lastCheckAt, n.lastCheckReason, n.inconclusive = r.LastCheckAt, r.LastCheckReason, r.Inconclusive
		}
		n.latency, n.latencyJitter = r.Latency, r.Jitter
		n.samples, n.checkSamples, n.passiveFailures, n.successEWMA = r.Samples, r.CheckSamples, r.PassiveFailures, r.SuccessEWMA
		if r.MeasuredRate > 0 && r.SpeedBytes > 0 && !r.SpeedAt.After(now) && now.Sub(r.SpeedAt) <= checkpointMaxAge {
			n.measuredRate, n.speedBytes, n.speedAt = r.MeasuredRate, r.SpeedBytes, r.SpeedAt
		}
		if !r.Suspect && r.Failures == 0 && public(r.IP) && !r.Verified.IsZero() && !r.Verified.After(now) && now.Sub(r.Verified) <= checkpointMaxAge {
			n.ip, n.verified = r.IP.Unmap(), r.Verified
			if r.Country.valid(now) {
				n.country = r.Country
				p.countries.mu.Lock()
				if p.countries.entries == nil {
					p.countries.entries = map[netip.Addr]exitCountry{}
				}
				if len(p.countries.entries) < countryCacheLimit {
					p.countries.entries[n.ip] = r.Country
				}
				p.countries.mu.Unlock()
			}
			n.restoredUntil = now.Add(checkpointGrace)
			n.next = time.Time{}
		} else if r.Suspect {
			n.next = time.Time{}
		} else if r.Failures > 0 || r.Inconclusive {
			n.next = minTime(r.Next, now.Add(time.Duration(p.healthLocked().MaxBackoffSeconds)*time.Second))
		}
	}
	p.restoreServicePoolsLocked(saved, now)
	heap.Init(&p.queue)
	return nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (p *Pool) saveHealth() error {
	p.mu.Lock()
	path := p.checkpointPath
	if path == "" {
		p.mu.Unlock()
		return nil
	}
	saved := healthCheckpoint{Version: 1, Probe: p.probeLocked(), Nodes: make(map[string]healthRecord)}
	p.snapshotAutoLocked(&saved, time.Now())
	p.snapshotDestinationsLocked(&saved, time.Now())
	p.snapshotServicePoolsLocked(&saved, time.Now())
	for id, n := range p.nodes {
		if n.verified.IsZero() && n.failures == 0 && !n.suspect && n.lastCheckAt.IsZero() {
			continue
		}
		saved.Nodes[id] = healthRecord{LastCheckAt: n.lastCheckAt, LastCheckReason: n.lastCheckReason, Inconclusive: n.inconclusive, Engine: n.node.Engine(), Country: n.country, IP: n.ip, Verified: n.verified, Next: n.next, SpeedAt: n.speedAt, Latency: n.latency, Jitter: n.latencyJitter, Failures: n.failures, CheckSamples: n.checkSamples, Samples: n.samples, PassiveFailures: n.passiveFailures, Suspect: n.suspect, SuccessEWMA: n.successEWMA, MeasuredRate: n.measuredRate, SpeedBytes: n.speedBytes}
	}
	p.mu.Unlock()
	f, err := os.CreateTemp(filepath.Dir(path), ".health-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(saved)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (p *Pool) checkpointHealth() {
	p.mu.Lock()
	dirty := p.checkpointDirty
	p.checkpointDirty = false
	p.mu.Unlock()
	if !dirty {
		return
	}
	if err := p.saveHealth(); err != nil {
		p.mu.Lock()
		p.checkpointDirty = true
		p.mu.Unlock()
		log.Printf("health checkpoint: %v", err)
	}
}
