package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"time"
	"tunoryx/internal/engine/singbox"
	"tunoryx/internal/feed"
)

const serviceWorkers = 2

type ServiceProbe struct {
	Family string
	URL    string
	kind   string
}

var serviceProbes = buildServiceProbes([]ServiceProbe{
	{"openai", "https://api.openai.com/v1/models", "openai"},
	{"youtube", "https://www.youtube.com/generate_204", "204"},
	{"anthropic", "https://api.anthropic.com/v1/models", "anthropic"},
	{"telegram", "https://telegram.org/", "200"},
	{"discord", "https://discord.com/api/v10/gateway", "gateway"},
	{"development", "https://api.github.com/", "200"},
	{"instagram", "https://www.instagram.com/", "200"},
	{"x-social", "https://x.com/", "200"},
	{"gemini", "https://generativelanguage.googleapis.com/$discovery/rest?version=v1beta", "200"},
	{"deepseek", "https://api.deepseek.com/models", "auth"},
	{"openrouter", "https://openrouter.ai/api/v1/models", "200"},
	{"perplexity", "https://www.perplexity.ai/", "200"},
	{"spotify", "https://open.spotify.com/", "200"},
	{"netflix", "https://www.netflix.com/", "200"},
	{"twitch", "https://www.twitch.tv/", "200"},
	{"tiktok", "https://www.tiktok.com/", "200"},
	{"facebook", "https://www.facebook.com/", "200"},
	{"whatsapp", "https://www.whatsapp.com/", "200"},
	{"reddit", "https://www.reddit.com/", "200"},
	{"wikipedia", "https://en.wikipedia.org/wiki/Main_Page", "200"},
	{"npm", "https://registry.npmjs.org/-/ping", "200"},
	{"pypi", "https://pypi.org/simple/", "200"},
	{"go-modules", "https://proxy.golang.org/github.com/google/uuid/@v/list", "200"},
	{"flutter", "https://pub.dev/api/packages/http", "200"},
	{"huggingface", "https://huggingface.co/api/models?limit=1", "200"},
	{"google-drive", "https://drive.google.com/drive/u/0/", "200"},
	{"vscode", "https://marketplace.visualstudio.com/", "200"},
	{"steam", "https://store.steampowered.com/", "200"},
})

func buildServiceProbes(curated []ServiceProbe) []ServiceProbe {
	seen := map[string]bool{}
	for _, probe := range curated {
		seen[probe.Family] = true
	}
	for _, rule := range serviceRules {
		if seen[rule.family] || len(rule.suffixes) == 0 {
			continue
		}
		curated = append(curated, ServiceProbe{rule.family, "https://" + rule.suffixes[0] + "/", "200"})
		seen[rule.family] = true
	}
	return curated
}

type ServicePoolSettings struct {
	Enabled         bool
	Strict          bool
	Families        []string
	IntervalMinutes int
	RetryMinutes    int
	TimeoutSeconds  int
}

func DefaultServicePoolSettings() ServicePoolSettings {
	return ServicePoolSettings{true, true, []string{"openai", "youtube", "anthropic", "telegram", "discord", "development", "instagram", "x-social", "gemini"}, 60, 10, 10}
}

func serviceProbe(family string) (ServiceProbe, bool) {
	for _, v := range serviceProbes {
		if v.Family == family {
			return v, true
		}
	}
	return ServiceProbe{}, false
}

func (s ServicePoolSettings) Valid() bool {
	if s.IntervalMinutes < 5 || s.IntervalMinutes > 1440 || s.RetryMinutes < 1 || s.RetryMinutes > s.IntervalMinutes || s.TimeoutSeconds < 3 || s.TimeoutSeconds > 30 || len(s.Families) > len(serviceProbes) || (s.Enabled && len(s.Families) == 0) {
		return false
	}
	seen := map[string]bool{}
	for _, family := range s.Families {
		if _, ok := serviceProbe(family); !ok || seen[family] {
			return false
		}
		seen[family] = true
	}
	return true
}

func (p *Pool) SetServicePoolSettings(s ServicePoolSettings) bool {
	if !s.Valid() {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s.Families = append([]string(nil), s.Families...)
	p.serviceSettings = s
	p.serviceEpoch++
	p.checkpointDirty = true
	return true
}

func (p *Pool) ServicePoolSettings() ServicePoolSettings {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.serviceSettings
	s.Families = append([]string(nil), s.Families...)
	return s
}

func (p *Pool) serviceEnabledLocked(family string) bool {
	if !p.serviceSettings.Enabled {
		return false
	}
	for _, f := range p.serviceSettings.Families {
		if f == family {
			return true
		}
	}
	return false
}

type serviceResult struct {
	IP           netip.Addr
	Generation   uint64
	CheckedAt    time.Time
	RetryAt      time.Time
	LatencyMS    int64
	HTTPStatus   int
	Ready        bool
	Inconclusive bool
	Reason       string
}

func (p *Pool) serviceResultLocked(n *entry, family string) (serviceResult, bool) {
	r, ok := n.serviceResults[family]
	return r, ok && r.Generation == n.generation && r.IP == n.ip && !r.CheckedAt.IsZero()
}

func (p *Pool) serviceReadyLocked(n *entry, family string, now time.Time) (serviceResult, bool) {
	if !p.serviceEnabledLocked(family) || !n.subscription || !p.freshLocked(n) || !n.restoredUntil.IsZero() {
		return serviceResult{}, false
	}
	r, ok := p.serviceResultLocked(n, family)
	return r, ok && r.Ready && now.Before(r.CheckedAt.Add(time.Duration(p.serviceSettings.IntervalMinutes)*time.Minute))
}

func (p *Pool) SetSubscriptionAvailability(disabled, subscribed map[string]bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.setSourceDisabledLocked(disabled)
	for id, n := range p.nodes {
		if n.subscription != subscribed[id] {
			n.subscription = subscribed[id]
			n.generation++
			n.serviceResults = nil
			n.serviceQueued = nil
			p.checkpointDirty = true
		}
	}
}

type serviceJob struct {
	node              *entry
	config            feed.Node
	id                string
	probe             ServiceProbe
	ip                netip.Addr
	generation, epoch uint64
	timeout           time.Duration
}

func (p *Pool) nextServiceJobLocked(now time.Time) (serviceJob, bool) {
	if !p.serviceSettings.Enabled || p.serviceChecking >= serviceWorkers {
		return serviceJob{}, false
	}
	var chosen serviceJob
	var oldest time.Time
	bestPriority := 3
	for id, n := range p.nodes {
		if !n.subscription || !p.freshLocked(n) || !n.restoredUntil.IsZero() || n.serviceRunning != "" || n.checking || p.claims[n.ip] != "" || p.exclusive[n.ip] {
			continue
		}
		for _, family := range p.serviceSettings.Families {
			r, valid := p.serviceResultLocked(n, family)
			due := time.Time{}
			priority := 2
			if valid {
				interval := p.serviceSettings.RetryMinutes
				if r.Ready {
					interval = p.serviceSettings.IntervalMinutes
				}
				due = r.CheckedAt.Add(time.Duration(interval) * time.Minute)
				if r.Ready {
					due = r.CheckedAt.Add(time.Duration(interval) * time.Minute * 4 / 5)
					if now.Before(r.CheckedAt.Add(time.Duration(interval) * time.Minute)) {
						priority = 1
					}
				}
				if r.RetryAt.After(due) {
					due = r.RetryAt
				}
			}
			if n.serviceQueued[family] {
				due = time.Time{}
				priority = 0
			}
			if now.Before(due) {
				continue
			}
			if chosen.node != nil && (priority > bestPriority || priority == bestPriority && (due.After(oldest) || (due.Equal(oldest) && (id > chosen.id || id == chosen.id && family >= chosen.probe.Family)))) {
				continue
			}
			probe, ok := serviceProbe(family)
			if !ok {
				continue
			}
			chosen = serviceJob{n, n.node, id, probe, n.ip, n.generation, p.serviceEpoch, time.Duration(p.serviceSettings.TimeoutSeconds) * time.Second}
			oldest, bestPriority = due, priority
		}
	}
	if chosen.node == nil {
		return serviceJob{}, false
	}
	delete(chosen.node.serviceQueued, chosen.probe.Family)
	chosen.node.serviceRunning = chosen.probe.Family
	p.serviceChecking++
	return chosen, true
}

func serviceResponseOK(probe ServiceProbe, status int, body []byte) bool {
	switch probe.kind {
	case "204":
		return status == http.StatusNoContent
	case "openai", "anthropic", "auth":
		if status != http.StatusUnauthorized {
			return false
		}
		var v struct {
			Error struct{ Message, Type, Code string }
		}
		if json.Unmarshal(body, &v) != nil {
			return false
		}
		message := strings.ToLower(v.Error.Message + " " + v.Error.Type + " " + v.Error.Code)
		return strings.Contains(message, "authentication") || strings.Contains(message, "api key") || strings.Contains(message, "api_key") || strings.Contains(message, "unauthorized") || strings.Contains(message, "bearer")
	case "gateway":
		if status != http.StatusOK {
			return false
		}
		var v struct{ URL string }
		if json.Unmarshal(body, &v) != nil {
			return false
		}
		u, err := url.Parse(v.URL)
		return err == nil && u.Scheme == "wss" && u.Hostname() == "gateway.discord.gg" && u.User == nil
	default:
		if status != http.StatusOK || len(body) == 0 {
			return false
		}
		content := strings.ToLower(string(body))
		return !strings.Contains(content, "<title>just a moment") && !strings.Contains(content, "<title>access denied") && !strings.Contains(content, "<title>request blocked")
	}
}

func (p *Pool) runServiceJob(parent context.Context, job serviceJob) {
	ctx, cancel := context.WithTimeout(WithTrafficCategory(parent, "service_benchmark"), job.timeout)
	defer cancel()
	start := time.Now()
	r := serviceResult{IP: job.ip, Generation: job.generation, Reason: "Connection failed"}
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
		return p.dial(ctx, job.config, addr)
	}}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if job.probe.kind != "200" || len(via) > 2 || req.URL.Scheme != "https" || req.URL.User != nil || (req.URL.Port() != "" && req.URL.Port() != "443") || classifyService(net.JoinHostPort(req.URL.Hostname(), "443")).Family != job.probe.Family {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, "GET", job.probe.URL, nil)
	var transient bool
	if err == nil {
		req.Header.Set("User-Agent", "Tunoryx-Service-Probe/1.0")
		req.Header.Set("Accept-Encoding", "identity")
		if job.probe.kind == "anthropic" {
			req.Header.Set("anthropic-version", "2023-06-01")
		}
		var resp *http.Response
		resp, err = client.Do(req)
		if err == nil {
			r.LatencyMS = max(1, time.Since(start).Milliseconds())
			r.HTTPStatus = resp.StatusCode
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8192))
			resp.Body.Close()
			r.Ready = readErr == nil && !strings.EqualFold(resp.Header.Get("Cf-Mitigated"), "challenge") && serviceResponseOK(job.probe, resp.StatusCode, body)
			r.Reason = "Unexpected response"
			if r.Ready {
				r.Reason = ""
			}
			if readErr != nil {
				r.Reason = "Response read failed"
			}
		} else if errors.Is(err, singbox.ErrOutboundCapacity) || errors.Is(err, singbox.ErrXrayUnavailable) {
			transient = true
		} else if errors.Is(err, context.DeadlineExceeded) {
			r.Reason = "Service test timed out"
		}
	}
	r.CheckedAt = time.Now()
	if r.LatencyMS == 0 {
		r.LatencyMS = max(1, time.Since(start).Milliseconds())
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.serviceChecking--
	job.node.serviceRunning = ""
	n := p.nodes[job.id]
	if n != job.node || job.epoch != p.serviceEpoch || n.generation != job.generation || n.ip != job.ip || !n.subscription || n.sourceDisabled || parent.Err() != nil {
		return
	}
	if transient {
		r.Reason = "Engine unavailable"
		r.Inconclusive = true
		r.Ready = false
		if old, ok := p.serviceResultLocked(n, job.probe.Family); ok && old.Ready && time.Now().Before(old.CheckedAt.Add(time.Duration(p.serviceSettings.IntervalMinutes)*time.Minute)) {
			old.RetryAt = time.Now().Add(time.Duration(p.serviceSettings.RetryMinutes) * time.Minute)
			n.serviceResults[job.probe.Family] = old
			p.checkpointDirty = true
			return
		}
	}
	if n.serviceResults == nil {
		n.serviceResults = map[string]serviceResult{}
	}
	n.serviceResults[job.probe.Family] = r
	p.checkpointDirty = true
}

type ServicePoolSummary struct {
	Family, URL                      string
	Enabled                          bool
	Ready, Failed, Pending, Checking int
}

type ServicePoolRow struct {
	ID, Protocol, IP, Status, Reason string
	CheckedAt                        time.Time
	LatencyMS                        int64
	HTTPStatus                       int
	Checking                         bool
	Queued                           bool
}

func (p *Pool) serviceRowLocked(id string, n *entry, family string, now time.Time) ServicePoolRow {
	row := ServicePoolRow{ID: id, Protocol: n.node.Type, Status: "Pending"}
	if n.ip.IsValid() {
		row.IP = n.ip.String()
	}
	if r, valid := p.serviceResultLocked(n, family); valid {
		row.CheckedAt, row.LatencyMS, row.HTTPStatus, row.Reason = r.CheckedAt, r.LatencyMS, r.HTTPStatus, r.Reason
		if _, ready := p.serviceReadyLocked(n, family, now); ready {
			row.Status = "Ready"
		} else if r.Inconclusive {
			row.Status = "Pending"
		} else if !r.Ready {
			row.Status = "Failed"
		} else {
			row.Status = "Expired"
		}
	}
	row.Checking = n.serviceRunning == family
	row.Queued = n.serviceQueued[family]
	if row.Checking && row.Status != "Ready" {
		row.Status = "Checking"
	}
	if !p.freshLocked(n) || !n.restoredUntil.IsZero() {
		row.Status = "Awaiting health"
	}
	return row
}

func (p *Pool) ServicePoolSummaries() []ServicePoolSummary {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	out := make([]ServicePoolSummary, 0, len(serviceProbes))
	subscribed := 0
	for _, n := range p.nodes {
		if n.subscription && !n.sourceDisabled {
			subscribed++
		}
	}
	for _, probe := range serviceProbes {
		s := ServicePoolSummary{Family: probe.Family, URL: probe.URL, Enabled: p.serviceEnabledLocked(probe.Family)}
		if !s.Enabled {
			s.Pending = subscribed
			out = append(out, s)
			continue
		}
		for id, n := range p.nodes {
			if !n.subscription || n.sourceDisabled {
				continue
			}
			row := p.serviceRowLocked(id, n, probe.Family, now)
			if row.Checking {
				s.Checking++
			}
			switch row.Status {
			case "Ready":
				s.Ready++
			case "Failed":
				s.Failed++
			case "Checking":
			default:
				s.Pending++
			}
		}
		out = append(out, s)
	}
	return out
}

func (p *Pool) ServicePoolRows(family string, offset, limit int) ([]ServicePoolRow, int, bool) {
	if _, ok := serviceProbe(family); !ok {
		return nil, 0, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	rows := []ServicePoolRow{}
	for id, n := range p.nodes {
		if n.subscription && !n.sourceDisabled {
			rows = append(rows, p.serviceRowLocked(id, n, family, now))
		}
	}
	rank := map[string]int{"Ready": 0, "Checking": 1, "Pending": 2, "Expired": 3, "Failed": 4, "Awaiting health": 5}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Status != b.Status {
			return rank[a.Status] < rank[b.Status]
		}
		if a.LatencyMS != b.LatencyMS {
			return a.LatencyMS < b.LatencyMS
		}
		return a.ID < b.ID
	})
	total := len(rows)
	offset = min(max(offset, 0), total)
	limit = min(max(limit, 1), 100)
	return rows[offset:min(offset+limit, total)], total, true
}

func (p *Pool) RetestService(family, id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.serviceEnabledLocked(family) {
		return false
	}
	if id != "" {
		n := p.nodes[id]
		if n == nil || !n.subscription || n.sourceDisabled {
			return false
		}
		queueServiceRetest(n, family)
	} else {
		for _, n := range p.nodes {
			if n.subscription {
				queueServiceRetest(n, family)
			}
		}
	}
	p.checkpointDirty = true
	return true
}

func queueServiceRetest(n *entry, family string) {
	if n.serviceQueued == nil {
		n.serviceQueued = map[string]bool{}
	}
	if n.serviceRunning != family {
		n.serviceQueued[family] = true
	}
}

func (p *Pool) invalidateServiceLocked(n *entry, family string) {
	if p.serviceEnabledLocked(family) {
		if r, valid := p.serviceResultLocked(n, family); valid && r.Ready {
			n.serviceResults[family] = serviceResult{IP: n.ip, Generation: n.generation, CheckedAt: time.Now(), Reason: "Client connection failed"}
			p.checkpointDirty = true
		}
	}
}

func (p *Pool) snapshotServicePoolsLocked(saved *healthCheckpoint, now time.Time) {
	saved.ServicePools = map[string]map[string]serviceResult{}
	for id, n := range p.nodes {
		if !n.subscription || n.sourceDisabled {
			continue
		}
		for family := range n.serviceResults {
			r, valid := p.serviceResultLocked(n, family)
			if !valid || now.Sub(r.CheckedAt) > checkpointMaxAge || r.CheckedAt.After(now) {
				continue
			}
			if saved.ServicePools[id] == nil {
				saved.ServicePools[id] = map[string]serviceResult{}
			}
			saved.ServicePools[id][family] = r
		}
	}
}

func (p *Pool) restoreServicePoolsLocked(saved healthCheckpoint, now time.Time) {
	for id, records := range saved.ServicePools {
		n := p.nodes[id]
		if n == nil || !n.subscription || n.sourceDisabled || !public(n.ip) {
			continue
		}
		for family, r := range records {
			if _, ok := serviceProbe(family); !ok || r.IP != n.ip || r.CheckedAt.IsZero() || r.CheckedAt.After(now) || now.Sub(r.CheckedAt) > checkpointMaxAge || r.LatencyMS < 0 {
				continue
			}
			if n.serviceResults == nil {
				n.serviceResults = map[string]serviceResult{}
			}
			r.Generation = n.generation
			n.serviceResults[family] = r
		}
	}
}
