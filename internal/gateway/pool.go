package gateway

import (
	"container/heap"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"runtime"
	"strings"
	"sync"
	"time"
	"tunoryx/internal/engine/singbox"
	"tunoryx/internal/feed"
	"tunoryx/internal/storage"
)

type entry struct {
	subscription                                   bool
	serviceRunning                                 string
	serviceQueued                                  map[string]bool
	serviceResults                                 map[string]serviceResult
	lastCheckReason                                string
	lastCheckAt                                    time.Time
	inconclusive                                   bool
	refreshChecking                                bool
	sourceDisabled                                 bool
	autoRates                                      map[string]autoRate
	country                                        exitCountry
	restoredUntil                                  time.Time
	passiveFailures, checkSamples                  int
	latencyJitter                                  time.Duration
	node                                           feed.Node
	ip                                             netip.Addr
	verified, next                                 time.Time
	latency                                        time.Duration
	failures                                       int
	checking, suspect, inUse                       bool
	generation                                     uint64
	uses, samples                                  int
	successEWMA                                    float64
	lastSelected                                   uint64
	targetFailures                                 map[string]time.Time
	queueIndex                                     int
	failedTarget                                   string
	retryTargetAfter                               time.Time
	measuredRate, speedBytes, downloaded, uploaded int64
	speedAt                                        time.Time
}
type outboundDialer interface {
	Dial(context.Context, feed.Node, string, string) (net.Conn, error)
}

type Pool struct {
	serviceSettings                                                    ServicePoolSettings
	serviceEpoch                                                       uint64
	serviceChecking                                                    int
	serviceTurn                                                        bool
	refreshChecking                                                    int
	refreshTurn                                                        bool
	completedChecks                                                    uint64
	checkBuckets                                                       [60]checkBucket
	accounting                                                         *TrafficLedger
	autoPins                                                           map[string]*autoPin
	autoDestinations                                                   map[destinationKey]destinationEvidence
	lastAutoSweep                                                      time.Time
	protectedBlocked                                                   uint64
	autoEvidence                                                       map[autoEvidenceKey]autoEvidence
	countries                                                          countryCache
	checkpointDirty                                                    bool
	checkpointPath                                                     string
	ipHistory                                                          map[netip.Addr]ipHistory
	lastHistorySweep                                                   time.Time
	health                                                             HealthSettings
	resources                                                          ResourceSettings
	queue                                                              schedule
	resolveHost                                                        func(context.Context, string) (string, error)
	importIDs                                                          map[string]string
	importMu                                                           sync.Mutex
	leases                                                             map[string]Lease
	claims                                                             map[netip.Addr]string
	bandwidthLimit                                                     int
	speed                                                              int64
	mu                                                                 sync.Mutex
	db                                                                 *storage.DB
	engine                                                             outboundDialer
	nodes                                                              map[string]*entry
	busy                                                               map[netip.Addr]bool
	ipUses                                                             map[netip.Addr]int
	exclusive                                                          map[netip.Addr]bool
	routingMode                                                        string
	sequence                                                           uint64
	sticky                                                             map[string]stickyExit
	limit, checking, maximum                                           int
	probe                                                              string
	Rejected                                                           int
	connections                                                        map[string]*activeConnection
	lastSample                                                         time.Time
	totalDown, totalUp                                                 int64
	speedTesting                                                       bool
	dialFailures, earlyFailures, noExit, dnsFailures, capacityFailures uint64
}
type Stats struct {
	ServiceChecking                                                                                int
	Pending, Failed, Disabled, Expired, Inconclusive, CheckingUnready, ActiveConfigs, NeverChecked int
	ChecksLastMinute, FirstChecksLastMinute                                                        int
	CompletedChecks                                                                                uint64
	XrayRequired, XrayUnavailable                                                                  int
	HealthReasons                                                                                  map[string]int
	ConfiguredWorkers                                                                              int
	Restored                                                                                       int
	ProtectedPins, ServiceObservations                                                             int
	ProtectedBlocked                                                                               uint64
	RoutingMode                                                                                    string
	DialFailures, EarlyFailures, NoExit, DNSFailures, CapacityFailures                             uint64
	SpeedBytesPerSecond, DownloadRate, UploadRate, Downloaded, Uploaded                            int64
	Available, Reserved, Connected                                                                 int
	HeapBytes                                                                                      uint64
	Goroutines                                                                                     int
	Nodes, Healthy, Unique, Active, Checking, Workers, Unsupported                                 int
}

func New(ctx context.Context, db *storage.DB, probe string, maximum int) (*Pool, error) {
	p := &Pool{importIDs: map[string]string{}, resolveHost: newDNSCache(resolve).lookup, db: db, engine: singbox.New(ctx), nodes: map[string]*entry{}, busy: map[netip.Addr]bool{}, limit: maximum, maximum: maximum, probe: probe}
	rows, e := db.Load()
	if e != nil {
		return nil, e
	}
	for id, s := range rows {
		var n feed.Node
		if e = json.Unmarshal([]byte(s), &n); e != nil {
			return nil, e
		}
		key := n.ImportKey()
		if existing := p.importIDs[key]; existing == "" || id < existing {
			p.importIDs[key] = id
		}
		p.nodes[id] = &entry{node: n, next: time.Now()}
		heap.Push(&p.queue, p.nodes[id])
	}
	return p, nil
}
func (p *Pool) Import(text string) (int, int, error) {
	return p.ImportTracked(text, nil)
}
func (p *Pool) ImportTracked(text string, ids map[string]bool) (int, int, error) {
	return p.ImportFiltered(text, ids, 0, nil)
}
func (p *Pool) ImportFiltered(text string, ids map[string]bool, limit int, protocols []string) (int, int, error) {
	report, err := p.ImportDetailed(text, ids, limit, protocols)
	return report.Added, report.Unsupported, err
}
func (p *Pool) ImportSummary(text string) (added, rejected, duplicates int, err error) {
	report, err := p.ImportDetailed(text, nil, 0, nil)
	return report.Added, report.Unsupported, report.Duplicates + report.AlreadyKnown, err
}

var reserved = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("2002::/16")}

func public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, r := range reserved {
		if r.Contains(a) {
			return false
		}
	}
	return true
}
func resolve(ctx context.Context, host string) (string, error) {
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if e != nil {
		return "", e
	}
	for _, a := range ips {
		if public(a) {
			return a.Unmap().String(), nil
		}
	}
	return "", errors.New("address denied")
}
func PublicDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, e := net.SplitHostPort(address)
	if e != nil {
		return nil, e
	}
	ip, e := resolve(ctx, host)
	if e != nil {
		return nil, e
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	return d.DialContext(ctx, network, net.JoinHostPort(ip, port))
}
func (p *Pool) dial(ctx context.Context, n feed.Node, target string) (net.Conn, error) {
	host, port, e := net.SplitHostPort(target)
	if e != nil {
		return nil, e
	}
	ip, e := p.resolveHost(ctx, host)
	if e != nil {
		return nil, e
	}
	return p.dialResolved(ctx, n, net.JoinHostPort(ip, port))
}
func (p *Pool) dialResolved(ctx context.Context, n feed.Node, target string) (net.Conn, error) {
	server, e := p.resolveHost(ctx, n.Host)
	if e != nil {
		return nil, e
	}
	c, err := p.engine.Dial(ctx, n, server, target)
	if err == nil && c != nil {
		c = p.accountConn(ctx, c, trafficCategory(ctx, "client_proxy"))
	}
	return c, err
}
func (p *Pool) Stats() Stats {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := Stats{Nodes: len(p.nodes), Active: len(p.busy), SpeedBytesPerSecond: p.speed, Workers: p.capacity(), Checking: p.checking, ServiceChecking: p.serviceChecking, Unsupported: p.Rejected}
	s.RoutingMode = p.modeLocked()
	s.ConfiguredWorkers = p.resourceLocked().Workers
	s.HealthReasons = map[string]int{}
	s.CompletedChecks = p.completedChecks
	now := time.Now()
	for _, bucket := range p.checkBuckets {
		if now.Unix()-bucket.second < 60 && now.Unix() >= bucket.second {
			s.ChecksLastMinute += bucket.total
			s.FirstChecksLastMinute += bucket.first
		}
	}
	s.ProtectedBlocked = p.protectedBlocked
	s.ServiceObservations = len(p.autoEvidence)
	for _, pin := range p.autoPins {
		if pin.confirmed && (pin.active > 0 || time.Since(pin.Last) < autoPinIdle) {
			s.ProtectedPins++
		}
	}
	s.DialFailures = p.dialFailures
	s.EarlyFailures = p.earlyFailures
	s.NoExit = p.noExit
	s.DNSFailures = p.dnsFailures
	s.CapacityFailures = p.capacityFailures
	ips := map[netip.Addr]bool{}
	eligible := map[netip.Addr]bool{}
	for _, n := range p.nodes {
		if !n.sourceDisabled {
			s.ActiveConfigs++
			if n.node.Engine() == feed.EngineXray {
				s.XrayRequired++
			}
			if n.lastCheckReason == "Xray executable unavailable" {
				s.XrayUnavailable++
			}
			if n.lastCheckReason != "" && !p.freshLocked(n) {
				s.HealthReasons[n.lastCheckReason]++
			}
			if n.lastCheckAt.IsZero() && n.checkSamples == 0 && n.failures == 0 && n.verified.IsZero() {
				s.NeverChecked++
			}
		}
		switch p.status(n) {
		case "pending":
			s.Pending++
		case "failed":
			s.Failed++
		case "disabled":
			s.Disabled++
		case "expired":
			s.Expired++
		case "inconclusive":
			s.Inconclusive++
		case "checking":
			s.CheckingUnready++
		}
		if p.freshLocked(n) {
			s.Healthy++
			if !n.restoredUntil.IsZero() {
				s.Restored++
			}
			ips[n.ip] = true
			if !n.inUse && (p.modeLocked() != RoutingUnique || n.restoredUntil.IsZero()) {
				eligible[n.ip] = true
			}
		}
	}
	s.Unique = len(ips)
	p.expireLocked()
	for ip := range eligible {
		if !p.busy[ip] && p.claims[ip] == "" {
			s.Available++
		}
	}
	s.Reserved = len(p.claims)
	s.Connected = len(p.connections)
	s.Downloaded, s.Uploaded = p.totalDown, p.totalUp
	for _, a := range p.connections {
		s.DownloadRate += a.DownloadRate
		s.UploadRate += a.UploadRate
		s.Downloaded += a.conn.down.Load()
		s.Uploaded += a.conn.up.Load()
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	s.HeapBytes = mem.HeapAlloc
	s.Goroutines = runtime.NumGoroutine()
	return s
}
func fresh(n *entry) bool {
	return !n.suspect && n.failures == 0 && n.ip.IsValid() && time.Since(n.verified) < 10*time.Minute
}
func (p *Pool) reserve() (*entry, netip.Addr) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.selectLocked("")
}
func (p *Pool) selectLocked(id string) (*entry, netip.Addr) {
	return p.selectExceptLocked(id, "", nil)
}
func (p *Pool) selectExceptLocked(id, target string, excluded map[*entry]bool) (*entry, netip.Addr) {
	p.expireLocked()
	if id != "" {
		if _, ok := p.leases[id]; !ok {
			return nil, netip.Addr{}
		}
	}
	var best *entry
	now := time.Now()
	for _, n := range p.nodes {
		if !excluded[n] && n.restoredUntil.IsZero() && !n.inUse && !n.targetBlocked(target, now) && p.freshLocked(n) && p.claims[n.ip] == id && !p.busy[n.ip] && (best == nil || n.routeCost(now) < best.routeCost(now)) {
			best = n
		}
	}
	if best == nil {
		return nil, netip.Addr{}
	}
	p.busy[best.ip] = true
	return best, best.ip
}
func (p *Pool) Connect(ctx context.Context, target string) (net.Conn, func(), error) {
	id, _ := ctx.Value(leaseKey{}).(string)
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		return nil, nil, err
	}
	resolved, err := p.resolveHost(ctx, host)
	if err != nil {
		p.mu.Lock()
		p.dnsFailures++
		p.mu.Unlock()
		return nil, nil, err
	}
	destination := net.JoinHostPort(resolved, port)
	if policyFrom(ctx, p.RoutingMode()).Direct {
		if id != "" {
			return nil, nil, errors.New("direct routing incompatible with reserved exit")
		}
		return p.connectDirect(ctx, destination, target)
	}
	target = net.JoinHostPort(strings.ToLower(strings.TrimSuffix(host, ".")), port)
	p.mu.Lock()
	health := p.healthLocked()
	p.mu.Unlock()
	tried := make(map[*entry]bool, health.Attempts)
	if attempt, ok := ctx.Value(autoAttemptsKey{}).(*autoAttempts); ok {
		tried = attempt.tried
	}
	var lastErr error
	for len(tried) < health.Attempts {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		p.mu.Lock()
		n, ip := p.selectConnectionLocked(ctx, id, target, tried)
		if n == nil {
			auto := autoRoute(ctx, policyFrom(ctx, p.modeLocked()), target, id)
			if auto.Protected && p.currentAutoPinLocked(auto, time.Now()) != nil {
				p.protectedBlocked++
				p.mu.Unlock()
				return nil, nil, errors.New("protected service exit unavailable; IP change denied")
			}
			if lastErr == nil {
				p.noExit++
			}
			p.mu.Unlock()
			break
		}
		generation := n.generation
		auto := autoRoute(ctx, policyFrom(ctx, p.modeLocked()), target, id)
		auto.region = nodeRegion(n)
		p.reserveAutoLocked(auto, ip, n.node.Key())
		dialTimeout := min(time.Duration(health.DialSeconds)*time.Second, max(2*time.Second, 3*n.latency+2*time.Second))
		p.mu.Unlock()
		tried[n] = true
		release := sync.OnceFunc(func() {
			p.mu.Lock()
			p.releaseUseLocked(n, ip)
			p.releaseAutoLocked(auto, ip)
			p.mu.Unlock()
		})
		attemptCtx, cancel := context.WithTimeout(ctx, dialTimeout)
		c, err := p.dialResolved(attemptCtx, n.node, destination)
		cancel()
		if err == nil && c == nil {
			err = errors.New("empty upstream connection")
		}
		if err != nil {
			if c != nil {
				c.Close()
			}
			if ctx.Err() == nil {
				p.mu.Lock()
				if errors.Is(err, singbox.ErrOutboundCapacity) {
					p.capacityFailures++
				} else if !errors.Is(err, context.Canceled) {
					p.dialFailures++
				}
				p.mu.Unlock()
			}
			if ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, singbox.ErrOutboundCapacity) {
				p.mu.Lock()
				p.recordServiceLocked(auto, ip, false)
				p.mu.Unlock()
				p.recordRouteFailure(auto, n, generation, ip, target)
			}
			release()
			lastErr = err
			continue
		}
		if ctx.Err() != nil {
			c.Close()
			release()
			lastErr = errors.New("exit verification changed during dial")
			continue
		}
		tracked, done, err := p.trackGeneration(context.WithValue(context.WithValue(ctx, intelligentRouteKey{}, auto), fallbackKey{}, len(tried) > 1), n, generation, ip, target, c, release)
		if errors.Is(err, errExitChanged) {
			lastErr = err
			continue
		}
		return tracked, done, err
	}
	if lastErr != nil {
		return nil, nil, errors.New("verified exits failed to connect")
	}
	return nil, nil, errors.New("no verified exit available")
}

func (p *Pool) markSuspectForTarget(n *entry, generation uint64, target string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.healthLocked().Passive || n.generation != generation || !p.freshLocked(n) {
		return
	}
	n.recordOutcome(false)
	p.checkpointDirty = true
	n.blockTarget(target, time.Now())
	n.passiveFailures++
	if n.passiveFailures < max(1, p.healthLocked().PassiveThreshold) {
		return
	}
	n.generation++
	n.suspect = true
	n.restoredUntil = time.Time{}
	if target != "" {
		n.failedTarget = target
		n.retryTargetAfter = time.Now().Add(time.Minute)
	}
	n.ip = netip.Addr{}
	n.next = time.Time{}
	if !n.checking {
		p.enqueueLocked(n)
	}
}

func (p *Pool) enqueueLocked(n *entry) {
	if n.sourceDisabled {
		return
	}
	if n.queueIndex > 0 {
		heap.Fix(&p.queue, n.queueIndex-1)
	} else {
		heap.Push(&p.queue, n)
	}
}

func (p *Pool) check(ctx context.Context, n *entry) {
	p.mu.Lock()
	health := p.healthLocked()
	revalidate := n.checkSamples > 0 || n.failures > 0
	probe := p.probeLocked()
	p.mu.Unlock()
	category := "health_check"
	if revalidate {
		category = "revalidation"
	}
	ctx, cancel := context.WithTimeout(WithTrafficCategory(ctx, category), time.Duration(health.TimeoutSeconds)*time.Second)
	defer cancel()
	p.mu.Lock()
	generation := n.generation
	p.mu.Unlock()
	ip, reason, inconclusive, resourceFailure, newLatency := p.healthProbe(ctx, n.node, probe)
	var country exitCountry
	if public(ip) && !resourceFailure && ctx.Err() == nil {
		country = p.lookupExitCountry(ctx, n.node, ip)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.checking--
	if n.refreshChecking {
		p.refreshChecking--
		n.refreshChecking = false
	}
	n.checking = false
	defer p.enqueueLocked(n)
	if n.generation != generation {
		n.next = time.Time{}
		return
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		n.next = time.Now()
		return
	}
	now := time.Now()
	first := n.lastCheckAt.IsZero() && n.checkSamples == 0 && n.failures == 0 && n.verified.IsZero()
	p.recordCheckLocked(now, first)
	n.lastCheckAt = now
	n.lastCheckReason = reason
	n.inconclusive = inconclusive || resourceFailure
	p.checkpointDirty = true
	if n.inconclusive {
		delay := time.Minute
		if resourceFailure {
			delay = 15 * time.Second
		}
		if reason == "Xray executable unavailable" {
			delay = 5 * time.Minute
		}
		n.next = now.Add(delay)
		return
	}
	p.checkpointDirty = true
	n.suspect = false
	n.restoredUntil = time.Time{}
	oldIP := n.ip
	oldCountry := n.country
	n.country = exitCountry{}
	n.ip = netip.Addr{}
	if public(ip) {
		n.lastCheckReason = ""
		n.ip = ip.Unmap()
		if country.valid(time.Now()) {
			n.country = country
		} else if oldIP == n.ip && oldCountry.valid(time.Now()) {
			n.country = oldCountry
		}
		if oldIP != n.ip {
			n.autoRates = nil
			if oldIP.IsValid() {
				n.generation++
			}
		}
		n.verified = time.Now()
		if n.checkSamples > 0 {
			delta := newLatency - n.latency
			if delta < 0 {
				delta = -delta
			}
			n.latencyJitter = (n.latencyJitter*4 + delta) / 5
		}
		n.latency = newLatency
		n.checkSamples++
		n.failures = 0
		n.passiveFailures = 0
		n.next = n.verified.Add(time.Duration(health.IntervalSeconds) * time.Second)
		if n.latency < 2*time.Second && p.limit < p.maximum {
			p.limit++
		}
	} else {
		n.autoRates = nil
		n.generation++
		n.failures++
		n.next = time.Now().Add(min(time.Duration(health.MaxBackoffSeconds)*time.Second, time.Minute<<min(10, n.failures-1)))
	}
}
func (p *Pool) Run(ctx context.Context) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var wg sync.WaitGroup
	defer p.checkpointHealth()
	defer wg.Wait()
	checkpoint := time.NewTicker(10 * time.Second)
	defer checkpoint.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-checkpoint.C:
			p.checkpointHealth()
		case <-ticker.C:
			p.mu.Lock()
			now := time.Now()
			if now.Sub(p.lastSample) >= time.Second {
				p.sampleLocked(now)
				p.pruneIPHistoryLocked(now)
				p.pruneAutoLocked(now)
			}
			limit := p.capacity()
			if p.speedTesting {
				limit = max(0, limit-1)
			}
			p.serviceTurn = !p.serviceTurn
			healthDue := len(p.queue) > 0 && !p.queue[0].next.After(now)
			serviceLimit := min(serviceWorkers, limit)
			if healthDue && limit > 1 {
				serviceLimit = min(serviceLimit, max(1, limit/4))
			}
			if !healthDue || limit > 1 || p.serviceTurn {
				for p.checking+p.serviceChecking < limit && p.serviceChecking < serviceLimit {
					job, ok := p.nextServiceJobLocked(now)
					if !ok {
						break
					}
					wg.Add(1)
					go func() { defer wg.Done(); p.runServiceJob(ctx, job) }()
				}
			}
			for p.checking+p.serviceChecking < limit && len(p.queue) > 0 && !p.queue[0].next.After(time.Now()) {
				n := p.popHealthLocked(now, limit)
				n.checking = true
				if n.ip.IsValid() && n.failures == 0 {
					n.refreshChecking = true
					p.refreshChecking++
				}
				p.checking++
				wg.Add(1)
				go func() { defer wg.Done(); p.check(ctx, n) }()
			}
			p.mu.Unlock()
		}
	}
}

func (p *Pool) capacity() int {
	r := p.resourceLocked()
	if r.Paused || p.accounting.budgetReached(r.DailyTestMiB) {
		return 0
	}
	v := min(p.maximum, max(4, 8*runtime.GOMAXPROCS(0)))
	switch r.Mode {
	case "eco":
		v = min(v, 4)
	case "manual", "turbo":
		v = r.Workers
	case "idle":
		if len(p.busy) > 0 || len(p.connections) > 0 {
			return 0
		}
	}
	if r.CPUPercent > 0 && r.CPUPercent < 100 {
		v = min(v, max(1, 8*runtime.GOMAXPROCS(0)*r.CPUPercent/100))
	}
	speed := p.speed
	if r.CapacityMbps > 0 {
		speed = int64(r.CapacityMbps) * 125000
	}
	if speed > 0 {
		v = min(v, max(1, int(speed*int64(r.BudgetPercent)/100/8192)))
	}
	if len(p.busy) > 0 || len(p.connections) > 0 {
		var traffic int64
		for _, a := range p.connections {
			traffic += a.DownloadRate + a.UploadRate
		}
		if speed <= 0 {
			return min(v, 1)
		}
		if traffic >= speed*int64(100-r.BudgetPercent)/100 {
			return 0
		}
		v = min(v, max(0, int((speed-traffic)*int64(r.BudgetPercent)/100/8192)))
	}
	return v
}
