package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

var errExitChanged = errors.New("exit verification changed during dial")

type connectionKey struct{}
type connectionObserverKey struct{}
type portalDiagnosticKey struct{}
type fallbackKey struct{}

func WithPortalDiagnostic(ctx context.Context, peer string) context.Context {
	ctx = context.WithValue(ctx, connectionKey{}, connectionMeta{Client: peer, Kind: "diagnostic"})
	return context.WithValue(ctx, portalDiagnosticKey{}, true)
}
func IsPortalDiagnostic(ctx context.Context) bool {
	v, _ := ctx.Value(portalDiagnosticKey{}).(bool)
	return v
}

func WithConnectionObserver(ctx context.Context, observer func(Connection)) context.Context {
	return context.WithValue(ctx, connectionObserverKey{}, observer)
}

type connectionMeta struct{ Client, Kind, Listener, Username string }
type trackedConn struct {
	net.Conn
	down, up          atomic.Int64
	closed, attempted atomic.Bool
	onFailure         func()
	onSuccess         func()
	succeeded         atomic.Bool
	failureReported   atomic.Bool
	firstWrite        atomic.Int64
	logFirstReply     atomic.Int64
	autoRoute         intelligentRoute
	firstReply        func(time.Duration)
	onRate            func(float64)
	rateMu            sync.Mutex
	rateBytes         int64
	rateTime          time.Duration
	lastTimeout       atomic.Bool
	initialWait       time.Duration
	initialTLS        bool
}

func (c *trackedConn) Read(b []byte) (int, error) {
	start := time.Now()
	n, e := c.Conn.Read(b)
	elapsed := time.Since(start)
	if ne, ok := e.(net.Error); ok && ne.Timeout() {
		c.lastTimeout.Store(true)
	} else {
		c.lastTimeout.Store(false)
	}
	c.down.Add(int64(n))
	if n > 0 {
		if first := c.firstWrite.Load(); first != 0 {
			delay := time.Since(time.Unix(0, first))
			c.logFirstReply.CompareAndSwap(0, max(1, delay.Nanoseconds()))
		}
	}
	if n > 0 && c.onRate != nil {
		c.rateMu.Lock()
		c.rateBytes += int64(n)
		c.rateTime += elapsed
		if c.rateBytes >= 128*1024 && c.rateTime >= 250*time.Millisecond {
			c.onRate(float64(c.rateBytes) / c.rateTime.Seconds())
			c.rateBytes, c.rateTime = 0, 0
		}
		c.rateMu.Unlock()
	}
	if n > 0 && (c.attempted.Load() || c.autoRoute.Protected) && c.succeeded.CompareAndSwap(false, true) {
		if c.initialTLS && b[0] != 22 {
			return n, e
		}
		if c.firstReply != nil {
			var delay time.Duration
			if first := c.firstWrite.Load(); first != 0 {
				delay = time.Since(time.Unix(0, first))
			}
			c.firstReply(delay)
		}
		if c.onSuccess != nil {
			c.onSuccess()
		}
	}
	if e != nil && c.down.Load() == 0 && c.attempted.Load() {
		c.reportFailure(e)
	}
	return n, e
}
func (c *trackedConn) Write(b []byte) (int, error) {
	if len(b) > 0 {
		c.attempted.Store(true)
		c.firstWrite.CompareAndSwap(0, time.Now().UnixNano())
	}
	n, e := c.Conn.Write(b)
	if ne, ok := e.(net.Error); ok && ne.Timeout() {
		c.lastTimeout.Store(true)
	}
	c.up.Add(int64(n))
	if e != nil && c.down.Load() == 0 {
		c.reportFailure(e)
	}
	return n, e
}
func (c *trackedConn) firstResponseExpired(window time.Duration) bool {
	v := c.firstWrite.Load()
	return v != 0 && c.down.Load() == 0 && time.Since(time.Unix(0, v)) >= window
}
func (c *trackedConn) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}
func (c *trackedConn) reportFailure(err error) {
	if c.closed.Load() || errors.Is(err, net.ErrClosed) || errors.Is(err, context.Canceled) || c.onFailure == nil {
		return
	}
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		return
	}
	if c.failureReported.CompareAndSwap(false, true) {
		c.onFailure()
	}
}
func (c *trackedConn) CloseWrite() error {
	if x, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return x.CloseWrite()
	}
	return nil
}

type Connection struct {
	Service, Behavior                                                        string
	ID, ProxyID, IP, Client, Kind, Destination, Protocol, Listener, Username string
	Started                                                                  time.Time
	Region                                                                   string
	LatencyMS                                                                int64
	Fallback                                                                 bool
	Downloaded, Uploaded, DownloadRate, UploadRate                           int64
}
type activeConnection struct {
	Connection
	conn             *trackedConn
	lastDown, lastUp int64
}

func (p *Pool) track(ctx context.Context, n *entry, ip netip.Addr, target string, c net.Conn, release func()) (net.Conn, func(), error) {
	p.mu.Lock()
	generation := n.generation
	p.mu.Unlock()
	return p.trackGeneration(ctx, n, generation, ip, target, c, release)
}
func (p *Pool) trackGeneration(ctx context.Context, n *entry, generation uint64, ip netip.Addr, target string, c net.Conn, release func()) (net.Conn, func(), error) {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		c.Close()
		release()
		return nil, nil, e
	}
	id := hex.EncodeToString(b[:])
	meta, _ := ctx.Value(connectionKey{}).(connectionMeta)
	auto, _ := ctx.Value(intelligentRouteKey{}).(intelligentRoute)
	nodeID := n.node.Key()
	tc := &trackedConn{Conn: c, autoRoute: auto, onFailure: func() {
		p.mu.Lock()
		p.earlyFailures++
		p.recordServiceLocked(auto, ip, false)
		p.mu.Unlock()
		p.recordRouteFailure(auto, n, generation, ip, target)
	}, onSuccess: func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if n.generation == generation {
			n.recordOutcome(true)
			p.recordServiceLocked(auto, ip, true)
			p.checkpointDirty = true
			n.passiveFailures = 0
		}
	}}
	if auto.Family != "" {
		tc.firstReply = func(delay time.Duration) {
			p.mu.Lock()
			defer p.mu.Unlock()
			if n.generation != generation || n.ip != ip {
				return
			}
			p.confirmAutoLocked(auto, ip, nodeID)
			p.recordDestinationLocked(auto, nodeID, ip, time.Now(), true, delay)
		}
		if auto.Behavior == "throughput" {
			tc.onRate = func(rate float64) {
				p.mu.Lock()
				defer p.mu.Unlock()
				if n.generation == generation && n.ip == ip && p.healthLocked().Passive {
					n.recordAutoRate(auto.Family, rate, time.Now())
				}
			}
		}
	}
	a := &activeConnection{Connection: Connection{Service: auto.Family, Behavior: auto.Behavior, ID: id, ProxyID: n.node.Key(), IP: ip.String(), Client: meta.Client, Kind: meta.Kind, Listener: meta.Listener, Username: meta.Username, Destination: target, Protocol: n.node.Type, Started: time.Now()}, conn: tc}
	p.mu.Lock()
	if !p.freshLocked(n) || n.generation != generation || n.ip != ip {
		p.mu.Unlock()
		c.Close()
		release()
		return nil, nil, errExitChanged
	}
	if p.connections == nil {
		p.connections = map[string]*activeConnection{}
	}
	p.connections[id] = a
	a.Region = nodeRegion(n)
	a.LatencyMS = n.latency.Milliseconds()
	tc.initialWait = min(8*time.Second, max(3*time.Second, 4*n.latency+time.Second))
	if v := p.autoDestinations[destinationKey{Node: nodeID, Target: auto.destination, IP: ip}]; v.TTFB > 0 {
		tc.initialWait = min(8*time.Second, max(tc.initialWait, 3*v.TTFB))
	}
	a.Fallback, _ = ctx.Value(fallbackKey{}).(bool)
	snapshot := a.Connection
	p.mu.Unlock()
	if observer, ok := ctx.Value(connectionObserverKey{}).(func(Connection)); ok {
		observer(snapshot)
	}
	return tc, func() {
		p.mu.Lock()
		if _, ok := p.connections[id]; ok {
			n.downloaded += tc.down.Load()
			n.uploaded += tc.up.Load()
			p.totalDown += tc.down.Load()
			p.totalUp += tc.up.Load()
			delete(p.connections, id)
		}
		p.mu.Unlock()
		release()
	}, nil
}
func (p *Pool) sampleLocked(now time.Time) {
	elapsed := now.Sub(p.lastSample).Seconds()
	if p.lastSample.IsZero() {
		elapsed = 1
	}
	if elapsed <= 0 {
		return
	}
	p.lastSample = now
	for _, a := range p.connections {
		d, u := a.conn.down.Load(), a.conn.up.Load()
		a.DownloadRate = int64(float64(d-a.lastDown) / elapsed)
		a.UploadRate = int64(float64(u-a.lastUp) / elapsed)
		a.lastDown, a.lastUp = d, u
	}
}
func (p *Pool) Connections() []Connection {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Connection, 0, len(p.connections))
	for _, a := range p.connections {
		v := a.Connection
		v.Downloaded = a.conn.down.Load()
		v.Uploaded = a.conn.up.Load()
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started.Before(out[j].Started) })
	return out
}
func (p *Pool) Disconnect(id string) bool {
	p.mu.Lock()
	a := p.connections[id]
	p.mu.Unlock()
	if a == nil {
		return false
	}
	a.conn.Close()
	return true
}

type IPView struct {
	IP, Status               string
	Configs, Healthy, Active int
	Latency                  int64
}

func (p *Pool) IPs() []IPView {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expireLocked()
	m := map[string]IPView{}
	available := map[string]bool{}
	for _, n := range p.nodes {
		if !n.ip.IsValid() {
			continue
		}
		k := n.ip.String()
		v := m[k]
		v.IP = k
		v.Configs++
		if p.freshLocked(n) {
			v.Healthy++
			if !n.inUse && (p.modeLocked() != RoutingUnique || n.restoredUntil.IsZero()) {
				available[k] = true
			}
			l := n.latency.Milliseconds()
			if v.Latency == 0 || l < v.Latency {
				v.Latency = l
			}
		}
		v.Status = "stale"
		if available[k] {
			v.Status = "available"
		}
		if p.claims[n.ip] != "" {
			v.Status = "reserved"
		}
		if p.busy[n.ip] {
			v.Status = "in_use"
			v.Active = max(1, p.ipUses[n.ip])
		}
		m[k] = v
	}
	for ip := range p.busy {
		k := ip.String()
		v := m[k]
		v.IP = k
		v.Status = "in_use"
		v.Active = max(1, p.ipUses[ip])
		m[k] = v
	}
	for ip := range p.claims {
		k := ip.String()
		v := m[k]
		v.IP = k
		if v.Active == 0 {
			v.Status = "reserved"
		}
		m[k] = v
	}
	out := make([]IPView, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}
func (p *Pool) Retest(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.nodes[id]
	if n == nil || n.sourceDisabled {
		return false
	}
	if !n.checking {
		n.next = time.Now()
		p.enqueueLocked(n)
	}
	return true
}
func (p *Pool) SpeedTest(ctx context.Context, id, endpoint string) error {
	if !ValidSpeedURL(endpoint) {
		return errors.New("speed probe unavailable")
	}
	p.mu.Lock()
	n := p.nodes[id]
	if n == nil || !p.freshLocked(n) || p.speedTesting || p.checking >= p.capacity() || (len(p.busy) > 0 || len(p.connections) > 0) || p.claims[n.ip] != "" {
		p.mu.Unlock()
		return errors.New("speed test unavailable or busy")
	}
	p.speedTesting = true
	p.mu.Unlock()
	defer func() { p.mu.Lock(); p.speedTesting = false; p.mu.Unlock() }()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return p.dial(WithTrafficCategory(ctx, "speed_test"), n.node, addr)
	}}
	defer tr.CloseIdleConnections()
	cl := http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if e != nil {
		return e
	}
	req.Header.Set("Range", "bytes=0-262143")
	req.Header.Set("Accept-Encoding", "identity")
	start := time.Now()
	resp, e := cl.Do(req)
	if e != nil {
		return errors.New("speed probe failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 206 {
		return errors.New("speed probe failed")
	}
	buf := make([]byte, 16384)
	var total int64
	for total < 262144 {
		if !p.idle() {
			return errors.New("user traffic takes priority")
		}
		k, e := resp.Body.Read(buf[:min(int64(len(buf)), 262144-total)])
		total += int64(k)
		if e == io.EOF {
			break
		}
		if e != nil {
			return errors.New("speed probe failed")
		}
	}
	if total < 65536 {
		return errors.New("sample too small")
	}
	p.mu.Lock()
	n.measuredRate = int64(float64(total) / time.Since(start).Seconds())
	n.speedAt = time.Now()
	p.checkpointDirty = true
	n.speedBytes = total
	p.mu.Unlock()
	return nil
}

type ClientExitView struct {
	Service, Behavior          string
	IP, Protocol, Region, Node string
	LatencyMS                  int64
	Count                      int
}

func (p *Pool) ClientExits(listener, user, ip string) []ClientExitView {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []ClientExitView{}
	indices := map[[4]string]int{}
	for _, a := range p.connections {
		host, _, err := net.SplitHostPort(a.Client)
		if err != nil {
			continue
		}
		addr, err := netip.ParseAddr(host)
		if err != nil || addr.WithZone("").Unmap().String() != ip || a.Listener != listener || a.Username != user || a.Kind == "diagnostic" {
			continue
		}
		key := [4]string{a.ProxyID, a.IP, a.Service, a.Behavior}
		if i, ok := indices[key]; ok {
			out[i].Count++
			continue
		}
		view := ClientExitView{Service: a.Service, Behavior: a.Behavior, IP: a.IP, Protocol: a.Protocol, Node: a.ProxyID[:min(10, len(a.ProxyID))], Count: 1, Region: a.Region, LatencyMS: a.LatencyMS}
		if n := p.nodes[a.ProxyID]; n != nil {
			if n.ip.String() == a.IP {
				view.Region = nodeRegion(n)
				view.LatencyMS = n.latency.Milliseconds()
			}
		}
		indices[key] = len(out)
		out = append(out, view)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IP == out[j].IP {
			if out[i].Node == out[j].Node {
				return out[i].Service < out[j].Service
			}
			return out[i].Node < out[j].Node
		}
		return out[i].IP < out[j].IP
	})
	return out
}
