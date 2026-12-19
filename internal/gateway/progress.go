package gateway

import (
	"sort"
	"strings"
	"time"
)

type Result struct {
	LastCheckReason                                                            string
	Region                                                                     string
	Restored                                                                   bool
	RealSuccessRate                                                            float64
	RealSamples                                                                int
	ID, Engine, Protocol, Status, IP, Server, Transport                        string
	Port                                                                       uint16
	TLS, Reality, Suspect                                                      bool
	Latency, Speed, SpeedBytes, DownloadRate, UploadRate, Downloaded, Uploaded int64
	SpeedAt, Verified, Next                                                    time.Time
	Failures, Active                                                           int
}
type Progress struct {
	Pending, Checking, Healthy, Failed, Disabled, Unique, Total int
	Expired, Inconclusive                                       int
	Results                                                     []Result
	Active, SpeedSamples, LatencySamples                        int
	AverageLatency, AverageSpeed, DownloadRate, UploadRate      int64
}

func (p *Pool) status(n *entry) string {
	switch {
	case n.sourceDisabled:
		return "disabled"
	case n.checking && !p.freshLocked(n):
		return "checking"
	case p.freshLocked(n):
		return "healthy"
	case n.inconclusive:
		return "inconclusive"
	case n.suspect || n.failures > 0:
		return "failed"
	case !n.verified.IsZero():
		return "expired"
	default:
		return "pending"
	}
}
func (p *Pool) resultLocked(id string, n *entry, live map[string]Result) Result {
	r := live[id]
	r.ID = id
	r.Region = nodeRegion(n)
	r.Protocol = n.node.Type
	r.Engine = n.node.Engine()
	r.LastCheckReason = n.lastCheckReason
	r.Status = p.status(n)
	r.Suspect = n.suspect
	r.Restored = !n.restoredUntil.IsZero() && p.freshLocked(n)
	if n.ip.IsValid() {
		r.IP = n.ip.String()
	}
	r.Server = n.node.Host
	r.Port = n.node.Port
	r.Transport = n.node.Transport
	r.TLS = n.node.TLS
	r.Reality = n.node.Reality
	r.Latency = n.latency.Milliseconds()
	r.Speed = n.measuredRate
	r.SpeedBytes = n.speedBytes
	r.SpeedAt = n.speedAt
	r.Verified = n.verified
	r.Next = n.next
	r.Failures = n.failures
	r.RealSamples = n.samples
	r.RealSuccessRate = n.successEWMA * 100
	r.Downloaded += n.downloaded
	r.Uploaded += n.uploaded
	return r
}
func (p *Pool) liveLocked() map[string]Result {
	m := map[string]Result{}
	for _, a := range p.connections {
		r := m[a.ProxyID]
		r.Active++
		r.DownloadRate += a.DownloadRate
		r.UploadRate += a.UploadRate
		r.Downloaded += a.conn.down.Load()
		r.Uploaded += a.conn.up.Load()
		m[a.ProxyID] = r
	}
	return m
}
func (p *Pool) Progress(ids []string) Progress {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := Progress{}
	ips := map[string]bool{}
	live := p.liveLocked()
	for _, id := range ids {
		n := p.nodes[id]
		if n == nil {
			continue
		}
		v.Total++
		r := live[id]
		v.Active += r.Active
		v.DownloadRate += r.DownloadRate
		v.UploadRate += r.UploadRate
		if p.freshLocked(n) {
			v.LatencySamples++
			v.AverageLatency += n.latency.Milliseconds()
			if !n.speedAt.IsZero() {
				v.SpeedSamples++
				v.AverageSpeed += n.measuredRate
			}
		}
		switch p.status(n) {
		case "checking":
			v.Checking++
		case "healthy":
			v.Healthy++
		case "failed":
			v.Failed++
		case "disabled":
			v.Disabled++
		case "expired":
			v.Expired++
		case "inconclusive":
			v.Inconclusive++
		default:
			v.Pending++
		}
		if p.freshLocked(n) {
			ips[n.ip.String()] = true
		}
		if len(v.Results) < 30 {
			v.Results = append(v.Results, p.resultLocked(id, n, live))
		}
	}
	v.Unique = len(ips)
	if v.LatencySamples > 0 {
		v.AverageLatency /= int64(v.LatencySamples)
	}
	if v.SpeedSamples > 0 {
		v.AverageSpeed /= int64(v.SpeedSamples)
	}
	return v
}
func (p *Pool) ProxyPage(ids []string, q, state, ip string, offset, limit int) ([]Result, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ids == nil {
		ids = make([]string, 0, len(p.nodes))
		for id := range p.nodes {
			ids = append(ids, id)
		}
		sort.Strings(ids)
	}
	live := p.liveLocked()
	out := make([]Result, 0, min(limit, len(ids)))
	total := 0
	q = strings.ToLower(q)
	for _, id := range ids {
		n := p.nodes[id]
		if n == nil {
			continue
		}
		if state != "" && state != p.status(n) && !(state == "active" && live[id].Active > 0) {
			continue
		}
		if ip != "" && n.ip.String() != ip {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(id+" "+n.node.Type+" "+n.node.Host+" "+n.ip.String()), q) {
			continue
		}
		if total >= offset && len(out) < limit {
			out = append(out, p.resultLocked(id, n, live))
		}
		total++
	}
	return out, total
}
func (p *Pool) Proxy(id string) (Result, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.nodes[id]
	if n == nil {
		return Result{}, false
	}
	return p.resultLocked(id, n, p.liveLocked()), true
}
