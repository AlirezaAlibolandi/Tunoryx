package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"tunoryx/internal/gateway"
	"tunoryx/internal/timebucket"
)

type clientPolicy struct {
	Name           string  `json:"name"`
	Blocked        bool    `json:"blocked"`
	Profile        string  `json:"profile"`
	MaxConnections int     `json:"maxConnections"`
	DownloadMbps   float64 `json:"downloadMbps"`
	UploadMbps     float64 `json:"uploadMbps"`
	DailyMiB       int64   `json:"dailyMiB"`
	MonthlyMiB     int64   `json:"monthlyMiB"`
	Expires        string  `json:"expires"`
}
type clientGroup struct {
	ID       string   `json:"id"`
	Networks []string `json:"networks"`
	clientPolicy
}
type clientExit struct {
	trafficCounter
	LastProxyID  string    `json:"lastProxyID"`
	LastProtocol string    `json:"lastProtocol"`
	LastListener string    `json:"lastListener"`
	Connections  int64     `json:"connections"`
	LastSeen     time.Time `json:"lastSeen"`
}
type clientRecord struct {
	Archived  bool         `json:"archived,omitempty"`
	IP        string       `json:"ip"`
	Policy    clientPolicy `json:"policy"`
	Approved  bool         `json:"approved"`
	FirstSeen time.Time    `json:"firstSeen"`
	LastSeen  time.Time    `json:"lastSeen"`
	trafficCounter
	Attempts     int64                        `json:"attempts"`
	Established  int64                        `json:"established"`
	Failed       int64                        `json:"failed"`
	Hours        map[string]trafficCounter    `json:"hours"`
	Days         map[string]trafficCounter    `json:"days"`
	Quarters     map[string]trafficCounter    `json:"quarters,omitempty"`
	Exits        map[string]clientExit        `json:"exits"`
	RouteHistory map[string][]portalExitEvent `json:"routeHistory,omitempty"`
}
type clientDisk struct {
	Routes    map[string]string        `json:"personalRoutes,omitempty"`
	Admission string                   `json:"admission"`
	Groups    []clientGroup            `json:"groups"`
	Clients   map[string]*clientRecord `json:"clients"`
}
type clientSession struct {
	routeKey      string
	selectedRoute string
	diagnostic    bool
	manager       *clientManager
	ip, exit      string
	ctx           context.Context
	cancel        context.CancelFunc
	policy        clientPolicy
	established   bool
}
type clientRuntime struct {
	sessions         map[*clientSession]bool
	reserved         int64
	next             [2]time.Time
	last             trafficCounter
	downRate, upRate int64
}
type clientManager struct {
	timezone   *timezoneSettings
	mu         sync.Mutex
	flushMu    sync.Mutex
	disk       clientDisk
	runtime    map[string]*clientRuntime
	path       string
	revision   uint64
	saved      uint64
	lastSample time.Time
	lastPrune  time.Time
}

func clientIP(addr string) string {
	host, _, e := net.SplitHostPort(addr)
	if e != nil {
		host = addr
	}
	ip, e := netip.ParseAddr(host)
	if e != nil {
		return ""
	}
	return ip.WithZone("").Unmap().String()
}
func newClientManager(dir string) (*clientManager, error) {
	m := &clientManager{path: filepath.Join(dir, "clients.json"), disk: clientDisk{Admission: "auto", Groups: []clientGroup{}, Clients: map[string]*clientRecord{}}, runtime: map[string]*clientRuntime{}, lastSample: time.Now()}
	b, e := os.ReadFile(m.path)
	if e == nil {
		if e = json.Unmarshal(b, &m.disk); e != nil {
			return nil, e
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	if m.disk.Clients == nil {
		m.disk.Clients = map[string]*clientRecord{}
	}
	if m.disk.Groups == nil {
		m.disk.Groups = []clientGroup{}
	}
	if m.disk.Admission != "auto" && m.disk.Admission != "approval" {
		return nil, errors.New("invalid client admission mode")
	}
	for ip, r := range m.disk.Clients {
		if r == nil || clientIP(ip) != ip || r.IP != ip {
			return nil, errors.New("invalid client record")
		}
		m.initRecord(r)
	}
	return m, nil
}
func (m *clientManager) initRecord(r *clientRecord) {
	if r.Hours == nil {
		r.Hours = map[string]trafficCounter{}
	}
	if r.Days == nil {
		r.Days = map[string]trafficCounter{}
	}
	if r.Quarters == nil {
		r.Quarters = map[string]trafficCounter{}
	}
	if r.Exits == nil {
		r.Exits = map[string]clientExit{}
	}
}
func (m *clientManager) runtimeFor(ip string) *clientRuntime {
	r := m.runtime[ip]
	if r == nil {
		r = &clientRuntime{sessions: map[*clientSession]bool{}, last: m.disk.Clients[ip].trafficCounter}
		m.runtime[ip] = r
	}
	return r
}
func (m *clientManager) record(ip string) *clientRecord {
	r := m.disk.Clients[ip]
	if r == nil && len(m.disk.Clients) < 4096 {
		now := time.Now().UTC()
		r = &clientRecord{IP: ip, FirstSeen: now, LastSeen: now, Approved: m.disk.Admission == "auto"}
		m.initRecord(r)
		m.disk.Clients[ip] = r
		m.revision++
	}
	return r
}
func minLimit[T int | int64 | float64](a, b T) T {
	if a == 0 {
		return b
	}
	if b == 0 {
		return a
	}
	return min(a, b)
}
func (m *clientManager) effective(r *clientRecord) (clientPolicy, string) {
	p := r.Policy
	p.Blocked = p.Blocked || r.Archived
	group := ""
	a, _ := netip.ParseAddr(r.IP)
	for _, g := range m.disk.Groups {
		matched := false
		for _, s := range g.Networks {
			if prefix, e := netip.ParsePrefix(s); e == nil && prefix.Contains(a) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		group = g.Name
		p.Blocked = p.Blocked || g.Blocked
		if p.Profile == "" {
			p.Profile = g.Profile
		}
		p.MaxConnections = minLimit(p.MaxConnections, g.MaxConnections)
		p.DownloadMbps = minLimit(p.DownloadMbps, g.DownloadMbps)
		p.UploadMbps = minLimit(p.UploadMbps, g.UploadMbps)
		p.DailyMiB = minLimit(p.DailyMiB, g.DailyMiB)
		p.MonthlyMiB = minLimit(p.MonthlyMiB, g.MonthlyMiB)
		if p.Expires == "" || (g.Expires != "" && expiryBefore(g.Expires, p.Expires)) {
			p.Expires = g.Expires
		}
		break
	}
	return p, group
}
func expiryBefore(a, b string) bool {
	x, e := time.Parse(time.RFC3339, a)
	y, f := time.Parse(time.RFC3339, b)
	return e == nil && f == nil && x.Before(y)
}
func clientTotal(v trafficCounter) int64 { return v.Downloaded + v.Uploaded }
func (r *clientRecord) series() timebucket.Series {
	return timebucket.Series{
		Day:     func(k string) timebucket.Counter { return timebucket.Counter(r.Days[k]) },
		Hour:    func(k string) timebucket.Counter { return timebucket.Counter(r.Hours[k]) },
		Quarter: func(k string) timebucket.Counter { return timebucket.Counter(r.Quarters[k]) },
	}
}
func (r *clientRecord) usageEstimate(now time.Time) (trafficCounter, trafficCounter, bool) {
	day := timebucket.DayStart(now)
	end := timebucket.ShiftDay(day, 1)
	series := r.series()
	d, da := series.Sum(day, end)
	month, ma := series.Sum(timebucket.MonthStart(now), end)
	return trafficCounter(d), trafficCounter(month), da || ma
}
func (r *clientRecord) usage(now time.Time) (trafficCounter, trafficCounter) {
	d, month, _ := r.usageEstimate(now)
	return d, month
}

type clientHistoryBucket struct {
	Time string `json:"time"`
	trafficCounter
}
type clientHistoryReport struct {
	Hours     []clientHistoryBucket `json:"hours"`
	Days      []clientHistoryBucket `json:"days"`
	Estimated bool                  `json:"estimated"`
}

func (r *clientRecord) history(now time.Time) clientHistoryReport {
	series := r.series()
	out := clientHistoryReport{Hours: make([]clientHistoryBucket, 0, 24), Days: make([]clientHistoryBucket, 0, 30)}
	hour := timebucket.HourStart(now)
	for i := 23; i >= 0; i-- {
		start := hour.Add(-time.Duration(i) * time.Hour)
		v, approx := series.Sum(start, start.Add(time.Hour))
		out.Estimated = out.Estimated || approx
		out.Hours = append(out.Hours, clientHistoryBucket{start.Format(time.RFC3339), trafficCounter(v)})
	}
	day := timebucket.DayStart(now)
	for start := timebucket.ShiftDay(day, -29); !start.After(day); {
		end := timebucket.ShiftDay(start, 1)
		v, approx := series.Sum(start, end)
		out.Estimated = out.Estimated || approx
		out.Days = append(out.Days, clientHistoryBucket{start.Format(time.RFC3339), trafficCounter(v)})
		start = end
	}
	return out
}

func (m *clientManager) remaining(r *clientRecord, p clientPolicy, now time.Time) int64 {
	if p.DailyMiB == 0 && p.MonthlyMiB == 0 {
		return math.MaxInt64
	}
	now = now.In(m.timezone.location())
	day := timebucket.DayStart(now)
	end := timebucket.ShiftDay(day, 1)
	series := r.series()
	left := int64(math.MaxInt64)
	if p.DailyMiB > 0 {
		d, _ := series.Sum(day, end)
		left = min(left, p.DailyMiB*1048576-clientTotal(trafficCounter(d)))
	}
	if p.MonthlyMiB > 0 {
		mo, _ := series.Sum(timebucket.MonthStart(now), end)
		left = min(left, p.MonthlyMiB*1048576-clientTotal(trafficCounter(mo)))
	}
	return max(0, left)
}
func (m *clientManager) begin(ctx context.Context, ip string) (*clientSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.record(ip)
	if r == nil {
		return nil, errors.New("client registry full")
	}
	now := time.Now().UTC()
	r.LastSeen = now
	m.revision++
	p, _ := m.effective(r)
	rt := m.runtimeFor(ip)
	if p.Blocked || !r.Approved {
		return nil, errors.New("client access denied")
	}
	if p.Expires != "" {
		t, e := time.Parse(time.RFC3339, p.Expires)
		if e != nil || !t.After(now) {
			return nil, errors.New("client access expired")
		}
	}
	if p.MaxConnections > 0 && len(rt.sessions) >= p.MaxConnections {
		return nil, errors.New("client connection limit reached")
	}
	if m.remaining(r, p, now) <= rt.reserved {
		return nil, errors.New("client quota exhausted")
	}
	child, cancel := context.WithCancel(ctx)
	s := &clientSession{manager: m, ip: ip, ctx: child, cancel: cancel, policy: p}
	rt.sessions[s] = true
	r.Attempts++
	return s, nil
}
func (s *clientSession) connect(c gateway.Connection) {
	m := s.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.disk.Clients[s.ip]
	if !s.established {
		s.established = true
		r.Established++
	}
	s.exit = c.IP
	if _, ok := r.Exits[s.exit]; !ok && len(r.Exits) >= 256 {
		s.exit = "other"
	}
	v := r.Exits[s.exit]
	v.Connections++
	v.LastProxyID = c.ProxyID
	v.LastProtocol = c.Protocol
	v.LastListener = c.Listener
	v.LastSeen = time.Now().UTC()
	r.Exits[s.exit] = v
	if !s.diagnostic {
		recordPortalExit(r, s.routeKey, s.selectedRoute, c)
	}
	m.revision++
}
func (s *clientSession) finish() {
	s.cancel()
	m := s.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	rt := m.runtime[s.ip]
	if !rt.sessions[s] {
		return
	}
	delete(rt.sessions, s)
	r := m.disk.Clients[s.ip]
	if !s.established {
		r.Failed++
	}
	r.LastSeen = time.Now().UTC()
	m.revision++
}
func (s *clientSession) reserve(n int) int {
	m := s.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.ctx.Err() != nil {
		return 0
	}
	r := m.disk.Clients[s.ip]
	p := s.policy
	if p.Blocked || !r.Approved {
		return 0
	}
	if p.Expires != "" {
		t, e := time.Parse(time.RFC3339, p.Expires)
		if e != nil || !t.After(time.Now()) {
			return 0
		}
	}
	rt := m.runtime[s.ip]
	n = int(min(int64(n), max(0, m.remaining(r, p, time.Now().UTC())-rt.reserved)))
	rt.reserved += int64(n)
	return n
}
func addClientBytes(v trafficCounter, n int, down bool) trafficCounter {
	if down {
		v.Downloaded += int64(n)
	} else {
		v.Uploaded += int64(n)
	}
	return v
}
func (s *clientSession) account(reserved, n int, down bool) {
	m := s.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	rt := m.runtime[s.ip]
	rt.reserved -= int64(reserved)
	if n <= 0 {
		return
	}
	r := m.disk.Clients[s.ip]
	now := time.Now().UTC()
	r.trafficCounter = addClientBytes(r.trafficCounter, n, down)
	hour, day := now.Format("2006-01-02T15"), now.Format("2006-01-02")
	r.Hours[hour] = addClientBytes(r.Hours[hour], n, down)
	r.Days[day] = addClientBytes(r.Days[day], n, down)
	q := timebucket.Quarter(now)
	r.Quarters[q] = addClientBytes(r.Quarters[q], n, down)
	if s.exit != "" {
		v := r.Exits[s.exit]
		v.trafficCounter = addClientBytes(v.trafficCounter, n, down)
		v.LastSeen = now
		r.Exits[s.exit] = v
	}
	r.LastSeen = now
	m.revision++
}
func (s *clientSession) pace(n int, down bool) error {
	m := s.manager
	m.mu.Lock()
	p := s.policy
	speed, i := p.UploadMbps, 1
	if down {
		speed, i = p.DownloadMbps, 0
	}
	rt := m.runtime[s.ip]
	now := time.Now()
	wait := time.Duration(0)
	if speed > 0 {
		start := rt.next[i]
		if start.Before(now) {
			start = now
		}
		end := start.Add(time.Duration(float64(n) * 8 / speed / 1e6 * float64(time.Second)))
		rt.next[i] = end
		wait = end.Sub(now)
	}
	m.mu.Unlock()
	if wait <= 0 {
		return s.ctx.Err()
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-s.ctx.Done():
		return s.ctx.Err()
	case <-t.C:
		return nil
	}
}

type clientTunnel struct {
	net.Conn
	s *clientSession
}

var errClientQuota = errors.New("client access or quota exhausted")

func (c *clientTunnel) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if c.s.ctx.Err() != nil {
		return 0, c.s.ctx.Err()
	}
	n, e := c.Conn.Read(b[:min(len(b), 32768)])
	if n == 0 {
		return n, e
	}
	allowed := c.s.reserve(n)
	if allowed == 0 {
		return 0, errClientQuota
	}
	if pe := c.s.pace(allowed, true); pe != nil {
		c.s.account(allowed, 0, true)
		return 0, pe
	}
	c.s.account(allowed, allowed, true)
	if allowed < n {
		return allowed, errClientQuota
	}
	return n, e
}
func (c *clientTunnel) Write(b []byte) (int, error) {
	total := 0
	for len(b) > 0 {
		a := c.s.reserve(min(len(b), 32768))
		if a == 0 {
			return total, errClientQuota
		}
		if e := c.s.pace(a, false); e != nil {
			c.s.account(a, 0, false)
			return total, e
		}
		n, e := c.Conn.Write(b[:a])
		c.s.account(a, n, false)
		total += n
		if e != nil {
			return total, e
		}
		if n != a {
			return total, io.ErrShortWrite
		}
		b = b[n:]
	}
	return total, nil
}
func (c *clientTunnel) Close() error { return c.Conn.Close() }
func (c *clientTunnel) CloseWrite() error {
	if v, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return v.CloseWrite()
	}
	return nil
}

type clientSessionKey struct{}

func wrapClient(ctx context.Context, c net.Conn) net.Conn {
	if s, ok := ctx.Value(clientSessionKey{}).(*clientSession); ok {
		return &clientTunnel{Conn: c, s: s}
	}
	return c
}
func (m *clientManager) flush() error {
	m.flushMu.Lock()
	defer m.flushMu.Unlock()
	m.mu.Lock()
	rev := m.revision
	if rev == m.saved {
		m.mu.Unlock()
		return nil
	}
	b, e := json.Marshal(m.disk)
	m.mu.Unlock()
	if e != nil {
		return e
	}
	if e = writePrivateJSON(m.path, json.RawMessage(b)); e != nil {
		return e
	}
	m.mu.Lock()
	m.saved = rev
	m.mu.Unlock()
	return nil
}
func (m *clientManager) persistLocked() error {
	if e := writePrivateJSON(m.path, m.disk); e != nil {
		return e
	}
	m.saved = m.revision
	return nil
}
func (m *clientManager) sample() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	elapsed := now.Sub(m.lastSample).Seconds()
	if elapsed <= 0 {
		return
	}
	prune := m.lastSample.UTC().Format("2006-01-02T15") != now.Format("2006-01-02T15")
	m.lastSample = now
	for ip, rt := range m.runtime {
		r := m.disk.Clients[ip]
		rt.downRate = int64(float64(r.Downloaded-rt.last.Downloaded) / elapsed)
		rt.upRate = int64(float64(r.Uploaded-rt.last.Uploaded) / elapsed)
		rt.last = r.trafficCounter
	}
	if !prune {
		return
	}
	hourCutoff := now.AddDate(0, 0, -timebucket.RetentionDays).Format(timebucket.HourKey)
	quarterCutoff := timebucket.Quarter(now.AddDate(0, 0, -timebucket.RetentionDays))
	for _, r := range m.disk.Clients {
		for k := range r.Quarters {
			if k < quarterCutoff {
				delete(r.Quarters, k)
				m.revision++
			}
		}
		for k := range r.Hours {
			if k < hourCutoff {
				delete(r.Hours, k)
				m.revision++
			}
		}
		for k := range r.Days {
			if k < now.AddDate(0, 0, -90).Format("2006-01-02") {
				delete(r.Days, k)
				m.revision++
			}
		}
	}
}
func (m *clientManager) run(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	i := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.sample()
			i++
			if i%5 == 0 {
				if e := m.flush(); e != nil {
					log.Printf("client statistics save failed: %v", e)
				}
			}
		}
	}
}

type clientSummary struct {
	Archived  bool         `json:"archived"`
	IP        string       `json:"ip"`
	Policy    clientPolicy `json:"policy"`
	Effective clientPolicy `json:"effective"`
	Group     string       `json:"group"`
	Approved  bool         `json:"approved"`
	FirstSeen time.Time    `json:"firstSeen"`
	LastSeen  time.Time    `json:"lastSeen"`
	trafficCounter
	UsageEstimated bool           `json:"usageEstimated"`
	Today          trafficCounter `json:"today"`
	Month          trafficCounter `json:"month"`
	Attempts       int64          `json:"attempts"`
	Established    int64          `json:"established"`
	Failed         int64          `json:"failed"`
	Active         int            `json:"active"`
	DownloadRate   int64          `json:"downloadRate"`
	UploadRate     int64          `json:"uploadRate"`
	ExitCount      int            `json:"exitCount"`
}

func (m *clientManager) summary(r *clientRecord) clientSummary {
	return m.summaryAt(r, time.Now().In(m.timezone.location()))
}
func (m *clientManager) summaryAt(r *clientRecord, now time.Time) clientSummary {
	p, g := m.effective(r)
	d, mo, approx := r.usageEstimate(now)
	v := clientSummary{Archived: r.Archived, IP: r.IP, Policy: r.Policy, Effective: p, Group: g, Approved: r.Approved, FirstSeen: r.FirstSeen, LastSeen: r.LastSeen, trafficCounter: r.trafficCounter, Today: d, Month: mo, UsageEstimated: approx, Attempts: r.Attempts, Established: r.Established, Failed: r.Failed, ExitCount: len(r.Exits)}
	if rt := m.runtime[r.IP]; rt != nil {
		v.Active = len(rt.sessions)
		v.DownloadRate = rt.downRate
		v.UploadRate = rt.upRate
	}
	return v
}
func (m *clientManager) list() []clientSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]clientSummary, 0, len(m.disk.Clients))
	for _, r := range m.disk.Clients {
		out = append(out, m.summary(r))
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Active > 0) != (out[j].Active > 0) {
			return out[i].Active > 0
		}
		if out[i].LastSeen.Equal(out[j].LastSeen) {
			return out[i].IP < out[j].IP
		}
		return out[i].LastSeen.After(out[j].LastSeen)
	})
	return out
}
func validateClientPolicy(p clientPolicy, v *customConfig) error {
	if len(p.Name) > 120 || p.MaxConnections < 0 || p.MaxConnections > 1024 || p.DownloadMbps < 0 || p.DownloadMbps > 10000 || p.UploadMbps < 0 || p.UploadMbps > 10000 || (p.DownloadMbps > 0 && p.DownloadMbps < 0.1) || (p.UploadMbps > 0 && p.UploadMbps < 0.1) || p.DailyMiB < 0 || p.DailyMiB > 1e9 || p.MonthlyMiB < 0 || p.MonthlyMiB > 1e9 {
		return errors.New("invalid client policy")
	}
	if p.Profile != "" {
		if _, ok := v.profile(p.Profile); !ok {
			return errors.New("unknown routing profile")
		}
	}
	if p.Expires != "" {
		if _, e := time.Parse(time.RFC3339, p.Expires); e != nil {
			return errors.New("invalid client expiry")
		}
	}
	return nil
}
func (m *clientManager) disconnectLocked(ip string) int {
	n := 0
	if rt := m.runtime[ip]; rt != nil {
		rt.next = [2]time.Time{}
		for s := range rt.sessions {
			s.cancel()
			n++
		}
	}
	return n
}
func compareInt64(a, b int64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
func (c *customization) clientRoutes(mux *http.ServeMux) {
	m := c.clients
	if m == nil {
		return
	}
	mux.HandleFunc("GET /api/clients", func(w http.ResponseWriter, r *http.Request) {
		rows := m.list()
		q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		state := r.URL.Query().Get("status")
		filtered := []clientSummary{}
		var total, online, active, archived int
		var today int64
		for _, v := range rows {
			if v.Archived {
				archived++
				if state != "archived" {
					continue
				}
			} else if state == "archived" {
				continue
			}
			total++
			if v.Active > 0 {
				online++
			}
			active += v.Active
			today += clientTotal(v.Today)
			if q != "" && !strings.Contains(strings.ToLower(v.IP+" "+v.Policy.Name+" "+v.Group), q) {
				continue
			}
			if state == "online" && v.Active == 0 || state == "offline" && v.Active > 0 || state == "pending" && v.Approved || state == "blocked" && !v.Effective.Blocked {
				continue
			}
			filtered = append(filtered, v)
		}
		order := r.URL.Query().Get("order")
		key := r.URL.Query().Get("sort")
		if order == "" {
			order = "desc"
			if key == "name" || key == "ip" {
				order = "asc"
			}
		}
		sort.SliceStable(filtered, func(i, j int) bool {
			a, b := filtered[i], filtered[j]
			cmp := 0
			switch key {
			case "name":
				cmp = strings.Compare(strings.ToLower(a.Policy.Name), strings.ToLower(b.Policy.Name))
			case "ip":
				ai, _ := netip.ParseAddr(a.IP)
				bi, _ := netip.ParseAddr(b.IP)
				cmp = ai.Compare(bi)
			case "today":
				cmp = compareInt64(clientTotal(a.Today), clientTotal(b.Today))
			case "total":
				cmp = compareInt64(clientTotal(a.trafficCounter), clientTotal(b.trafficCounter))
			case "active":
				cmp = compareInt64(int64(a.Active), int64(b.Active))
			case "download":
				cmp = compareInt64(a.DownloadRate, b.DownloadRate)
			case "upload":
				cmp = compareInt64(a.UploadRate, b.UploadRate)
			default:
				cmp = a.LastSeen.Compare(b.LastSeen)
			}
			if cmp == 0 {
				return a.IP < b.IP
			}
			if order == "asc" {
				return cmp < 0
			}
			return cmp > 0
		})
		o, l := pagination(r)
		start := min(o, len(filtered))
		respond(w, map[string]any{"items": filtered[start:min(start+l, len(filtered))], "total": len(filtered), "clients": total, "online": online, "active": active, "today": today, "archived": archived})
	})
	mux.HandleFunc("GET /api/clients/export", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="tunoryx-clients.csv"`)
		cw := csv.NewWriter(w)
		_ = cw.Write([]string{"IP", "Name", "Downloaded bytes", "Uploaded bytes", "Connections established", "Failed attempts"})
		for _, v := range m.list() {
			name := v.Policy.Name
			if name != "" && strings.ContainsRune("=+-@\t\r\n", rune(name[0])) {
				name = "'" + name
			}
			_ = cw.Write([]string{v.IP, name, strconv.FormatInt(v.Downloaded, 10), strconv.FormatInt(v.Uploaded, 10), strconv.FormatInt(v.Established, 10), strconv.FormatInt(v.Failed, 10)})
		}
		cw.Flush()
	})
	mux.HandleFunc("GET /api/clients/{ip}", func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r.PathValue("ip"))
		m.mu.Lock()
		v := m.disk.Clients[ip]
		if v == nil {
			m.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		now := time.Now().In(m.timezone.location())
		b, e := json.Marshal(map[string]any{"client": m.summaryAt(v, now), "hours": v.Hours, "days": v.Days, "history": v.history(now), "timeZone": now.Location().String(), "exits": v.Exits})
		m.mu.Unlock()
		if e != nil {
			http.Error(w, "client serialization failed", 500)
			return
		}
		var data map[string]json.RawMessage
		_ = json.Unmarshal(b, &data)
		connections := []gateway.Connection{}
		for _, a := range c.pool.Connections() {
			if clientIP(a.Client) == ip {
				connections = append(connections, a)
			}
		}
		data["connections"], _ = json.Marshal(connections)
		respond(w, data)
	})
	mux.HandleFunc("PUT /api/clients/{ip}", func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r.PathValue("ip"))
		var p struct {
			Policy   clientPolicy `json:"policy"`
			Approved bool         `json:"approved"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&p) != nil || validateClientPolicy(p.Policy, c.current.Load()) != nil {
			http.Error(w, "invalid client policy", 400)
			return
		}
		m.flushMu.Lock()
		defer m.flushMu.Unlock()
		m.mu.Lock()
		v := m.disk.Clients[ip]
		if v == nil {
			m.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		oldPolicy, oldApproved, rev := v.Policy, v.Approved, m.revision
		old := v.Policy
		old.Name = p.Policy.Name
		changed := old != p.Policy || v.Approved != p.Approved
		v.Policy = p.Policy
		v.Approved = p.Approved
		m.revision++
		if e := m.persistLocked(); e != nil {
			v.Policy = oldPolicy
			v.Approved = oldApproved
			m.revision = rev
			m.mu.Unlock()
			http.Error(w, "client settings save failed", 500)
			return
		}
		if changed {
			m.disconnectLocked(ip)
		}
		m.mu.Unlock()
		w.WriteHeader(204)
	})
	c.clientLifecycleRoutes(mux)
	mux.HandleFunc("POST /api/clients/{ip}/disconnect", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		n := m.disconnectLocked(clientIP(r.PathValue("ip")))
		m.mu.Unlock()
		respond(w, map[string]int{"disconnected": n})
	})
	mux.HandleFunc("POST /api/clients/{ip}/reset", func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r.PathValue("ip"))
		m.flushMu.Lock()
		defer m.flushMu.Unlock()
		m.mu.Lock()
		defer m.mu.Unlock()
		v := m.disk.Clients[ip]
		if v == nil {
			http.NotFound(w, r)
			return
		}
		if rt := m.runtime[ip]; rt != nil && len(rt.sessions) > 0 {
			http.Error(w, "disconnect client before resetting usage", 409)
			return
		}
		old, rev := *v, m.revision
		v.trafficCounter = trafficCounter{}
		v.Attempts = 0
		v.Established = 0
		v.Failed = 0
		v.Hours = map[string]trafficCounter{}
		v.Days = map[string]trafficCounter{}
		v.Quarters = map[string]trafficCounter{}
		v.Exits = map[string]clientExit{}
		v.RouteHistory = nil
		m.revision++
		if e := m.persistLocked(); e != nil {
			*v = old
			m.revision = rev
			http.Error(w, "client usage reset failed", 500)
			return
		}
		delete(m.runtime, ip)
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/client-groups", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		type groupUsage struct {
			Clients int `json:"clients"`
			Active  int `json:"active"`
			trafficCounter
		}
		stats := map[string]groupUsage{}
		for _, r := range m.disk.Clients {
			c := m.summary(r)
			if c.Group == "" {
				continue
			}
			v := stats[c.Group]
			v.Clients++
			v.Active += c.Active
			v.Downloaded += c.Downloaded
			v.Uploaded += c.Uploaded
			stats[c.Group] = v
		}
		respond(w, map[string]any{"admission": m.disk.Admission, "groups": m.disk.Groups, "stats": stats})
	})
	mux.HandleFunc("PUT /api/client-groups", func(w http.ResponseWriter, r *http.Request) {
		var v struct {
			Admission string        `json:"admission"`
			Groups    []clientGroup `json:"groups"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 131072)).Decode(&v) != nil || (v.Admission != "auto" && v.Admission != "approval") || len(v.Groups) > 64 {
			http.Error(w, "invalid client groups", 400)
			return
		}
		ids := map[string]bool{}
		names := map[string]bool{}
		for _, g := range v.Groups {
			if !validID(g.ID) || ids[g.ID] || strings.TrimSpace(g.Name) == "" || names[strings.ToLower(strings.TrimSpace(g.Name))] || len(g.Networks) == 0 || len(g.Networks) > 128 || validateClientPolicy(g.clientPolicy, c.current.Load()) != nil {
				http.Error(w, "invalid client group", 400)
				return
			}
			ids[g.ID] = true
			names[strings.ToLower(strings.TrimSpace(g.Name))] = true
			for _, s := range g.Networks {
				if _, e := netip.ParsePrefix(s); e != nil {
					http.Error(w, "invalid client CIDR", 400)
					return
				}
			}
		}
		m.flushMu.Lock()
		defer m.flushMu.Unlock()
		m.mu.Lock()
		oldAdmission, oldGroups, rev := m.disk.Admission, m.disk.Groups, m.revision
		m.disk.Admission = v.Admission
		m.disk.Groups = v.Groups
		m.revision++
		if e := m.persistLocked(); e != nil {
			m.disk.Admission = oldAdmission
			m.disk.Groups = oldGroups
			m.revision = rev
			m.mu.Unlock()
			http.Error(w, "client groups save failed", 500)
			return
		}
		for ip := range m.runtime {
			m.disconnectLocked(ip)
		}
		m.mu.Unlock()
		w.WriteHeader(204)
	})
}
