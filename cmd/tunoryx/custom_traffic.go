package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type trafficCounter struct {
	Downloaded int64 `json:"downloaded"`
	Uploaded   int64 `json:"uploaded"`
}
type trafficMeter struct {
	mu       sync.Mutex
	counters map[string]trafficCounter
	pacing   map[string]time.Time
	path     string
	dirty    bool
}

func newTrafficMeter(dir string) (*trafficMeter, error) {
	m := &trafficMeter{counters: map[string]trafficCounter{}, pacing: map[string]time.Time{}, path: filepath.Join(dir, "proxy-user-traffic.json")}
	b, e := os.ReadFile(m.path)
	if e == nil {
		if e = json.Unmarshal(b, &m.counters); e != nil {
			return nil, e
		}
		if m.counters == nil {
			m.counters = map[string]trafficCounter{}
		}
		for _, v := range m.counters {
			if v.Downloaded < 0 || v.Uploaded < 0 || v.Downloaded > math.MaxInt64-v.Uploaded {
				return nil, errors.New("invalid usage counter")
			}
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	return m, nil
}
func (m *trafficMeter) flush() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.dirty {
		return nil
	}
	if e := writePrivateJSON(m.path, m.counters); e != nil {
		return e
	}
	m.dirty = false
	return nil
}
func (m *trafficMeter) run(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = m.flush()
		}
	}
}
func (m *trafficMeter) remaining(key string, quota int64) int64 {
	if quota <= 0 || key == "" {
		return math.MaxInt64
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.counters[key]
	return max(0, quota-v.Downloaded-v.Uploaded)
}
func (m *trafficMeter) consume(key string, quota int64, n int, download bool) int {
	if key == "" {
		return n
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.counters[key]
	allowed := int64(n)
	if quota > 0 {
		allowed = min(allowed, max(0, quota-v.Downloaded-v.Uploaded))
	}
	allowed = min(allowed, math.MaxInt64-v.Downloaded-v.Uploaded)
	if download {
		v.Downloaded += allowed
	} else {
		v.Uploaded += allowed
	}
	m.counters[key] = v
	m.dirty = true
	return int(allowed)
}
func (m *trafficMeter) refund(key string, n int) {
	if n <= 0 || key == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.counters[key]
	v.Uploaded = max(0, v.Uploaded-int64(n))
	m.counters[key] = v
	m.dirty = true
}
func (m *trafficMeter) pace(ctx context.Context, key string, mbps float64, n int) error {
	if mbps <= 0 || n <= 0 || key == "" {
		return nil
	}
	m.mu.Lock()
	now := time.Now()
	start := m.pacing[key]
	if start.Before(now) {
		start = now
	}
	delay := time.Duration(float64(n) * 8 / mbps / 1e6 * float64(time.Second))
	m.pacing[key] = start.Add(delay)
	wait := start.Sub(now)
	m.mu.Unlock()
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

var errQuota = errors.New("proxy user traffic quota exhausted")

type meteredTunnel struct {
	net.Conn
	meter                  *trafficMeter
	ctx                    context.Context
	cancel                 context.CancelFunc
	user, listener         string
	quota                  int64
	userMbps, listenerMbps float64
}

func (c *meteredTunnel) Read(b []byte) (int, error) {
	if c.meter.remaining(c.user, c.quota) == 0 {
		return 0, errQuota
	}
	n, e := c.Conn.Read(b[:min(len(b), 32*1024)])
	if n == 0 {
		return n, e
	}
	allowed := c.meter.consume(c.user, c.quota, n, true)
	if err := c.pace(allowed); err != nil {
		return 0, err
	}
	if allowed < n {
		return allowed, errQuota
	}
	return allowed, e
}
func (c *meteredTunnel) Write(b []byte) (int, error) {
	total := 0
	for len(b) > 0 {
		part := b[:min(len(b), 32*1024)]
		allowed := c.meter.consume(c.user, c.quota, len(part), false)
		if allowed == 0 {
			return total, errQuota
		}
		if e := c.pace(allowed); e != nil {
			c.meter.refund(c.user, allowed)
			return total, e
		}
		n, e := c.Conn.Write(part[:allowed])
		total += n
		c.meter.refund(c.user, allowed-n)
		if e != nil {
			return total, e
		}
		if n < allowed {
			return total, io.ErrShortWrite
		}
		if allowed < len(part) {
			return total, errQuota
		}
		b = b[n:]
	}
	return total, nil
}
func (c *meteredTunnel) pace(n int) error {
	if e := c.meter.pace(c.ctx, "listener:"+c.listener, c.listenerMbps, n); e != nil {
		return e
	}
	return c.meter.pace(c.ctx, "user:"+c.user, c.userMbps, n)
}
func (c *meteredTunnel) Close() error { c.cancel(); return c.Conn.Close() }
func (c *meteredTunnel) CloseWrite() error {
	if h, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return h.CloseWrite()
	}
	return nil
}
func (m *customization) wrapTraffic(v *customConfig, l customListener, ctx context.Context, c net.Conn, user string) net.Conn {
	var quota int64
	var speed float64
	for _, u := range v.Users {
		if u.Username == user {
			quota = u.QuotaMiB * 1048576
			speed = u.BandwidthMbps
			break
		}
	}
	if user == "" && l.BandwidthMbps == 0 {
		return c
	}
	child, cancel := context.WithCancel(ctx)
	return &meteredTunnel{Conn: c, meter: m.traffic, ctx: child, cancel: cancel, user: user, listener: l.ID, quota: quota, userMbps: speed, listenerMbps: l.BandwidthMbps}
}
func (m *customization) usageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/customization/usage", func(w http.ResponseWriter, r *http.Request) {
		type row struct {
			Username string `json:"username"`
			Active   int    `json:"active"`
			trafficCounter
		}
		out := []row{}
		v := m.current.Load()
		m.activeMu.Lock()
		m.traffic.mu.Lock()
		for _, u := range v.Users {
			out = append(out, row{u.Username, m.active["user:"+u.Username], m.traffic.counters[u.Username]})
		}
		m.traffic.mu.Unlock()
		m.activeMu.Unlock()
		respond(w, out)
	})
	mux.HandleFunc("POST /api/customization/usage/{username}/reset", func(w http.ResponseWriter, r *http.Request) {
		user := r.PathValue("username")
		found := false
		for _, u := range m.current.Load().Users {
			if u.Username == user {
				found = true
				break
			}
		}
		if !found {
			http.NotFound(w, r)
			return
		}
		m.activeMu.Lock()
		defer m.activeMu.Unlock()
		if m.active["user:"+user] > 0 {
			http.Error(w, "disconnect the user before resetting usage", 409)
			return
		}
		m.traffic.mu.Lock()
		old := m.traffic.counters[user]
		delete(m.traffic.counters, user)
		m.traffic.dirty = true
		m.traffic.mu.Unlock()
		if e := m.traffic.flush(); e != nil {
			m.traffic.mu.Lock()
			m.traffic.counters[user] = old
			m.traffic.dirty = true
			m.traffic.mu.Unlock()
			http.Error(w, "usage save failed", 500)
			return
		}
		w.WriteHeader(204)
	})
}
func (m *customization) listenerRuntimeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/customization/listeners", func(w http.ResponseWriter, r *http.Request) {
		type row struct {
			ID, Name, Address, State string
			Active                   int
			ClientAddresses          []string
		}
		ips, preferred := interfaceIPs(), requestIP(r)
		m.mu.Lock()
		v := m.current.Load()
		m.activeMu.Lock()
		primary := bindEndpoint(m.primaryHost, m.primary)
		out := []row{{"primary", "Primary", primary, "running", m.active["listener:primary"], advertisedEndpoints(primary, ips, preferred)}}
		for _, l := range v.Listeners {
			state := "disabled"
			if l.Enabled {
				state = "unavailable"
				if a := m.running[listenerAddr(l)]; a != nil {
					select {
					case <-a.done:
					default:
						state = "running"
					}
				}
			}
			addresses := []string{}
			if state == "running" {
				addresses = advertisedEndpoints(listenerAddr(l), ips, preferred)
			}
			out = append(out, row{l.ID, l.Name, listenerAddr(l), state, m.active["listener:"+l.ID], addresses})
		}
		m.activeMu.Unlock()
		m.mu.Unlock()
		respond(w, out)
	})
}
