package gateway

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

func (p *Pool) Calibrate(ctx context.Context, endpoint string) {
	client := http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{DialContext: p.MeteredPublicDial("calibration"), DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for {
		if p.canStartCalibration() {
			func() {
				req, e := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
				if e != nil {
					return
				}
				req.Header.Set("Range", "bytes=0-262143")
				req.Header.Set("Accept-Encoding", "identity")
				start := time.Now()
				resp, e := client.Do(req)
				if e != nil {
					return
				}
				defer resp.Body.Close()
				if resp.StatusCode != 200 && resp.StatusCode != 206 {
					return
				}
				var total int64
				buf := make([]byte, 16384)
				for total < 262144 && p.idle() {
					n, e := resp.Body.Read(buf[:min(int64(len(buf)), 262144-total)])
					total += int64(n)
					if e == io.EOF {
						break
					}
					if e != nil {
						return
					}
				}
				if total < 65536 {
					return
				}
				rate := float64(total) / time.Since(start).Seconds()
				p.mu.Lock()
				p.speed = int64(rate)
				p.bandwidthLimit = max(1, min(p.maximum, int(rate*0.15/8192)))
				p.mu.Unlock()
			}()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Minute):
		}
	}
}
func ValidSpeedURL(s string) bool {
	u, e := url.Parse(s)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" {
		return false
	}
	if u.Port() != "" {
		n, e := strconv.Atoi(u.Port())
		return e == nil && n > 0 && n <= 65535
	}
	return true
}

func (p *Pool) idle() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.busy) == 0 && len(p.connections) == 0 && !p.resourceLocked().Paused
}

func (p *Pool) canStartCalibration() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.busy) == 0 && len(p.connections) == 0 && !p.resourceLocked().Paused && !p.accounting.budgetReached(p.resourceLocked().DailyTestMiB)
}

func (p *Pool) SampleSpeeds(ctx context.Context, endpoint string) {
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		p.mu.Lock()
		id := ""
		var chosen *entry
		if p.healthLocked().AutoSpeed && len(p.busy) == 0 && len(p.connections) == 0 && p.speed >= 128*1024 && p.checking+p.serviceChecking < p.capacity() && !p.speedTesting {
			now := time.Now()
			for key, n := range p.nodes {
				if !p.freshLocked(n) || p.claims[n.ip] != "" || now.Sub(n.speedAt) < 30*time.Minute {
					continue
				}
				if chosen == nil || n.speedAt.Before(chosen.speedAt) || (n.speedAt.Equal(chosen.speedAt) && n.routeCost(now) < chosen.routeCost(now)) {
					chosen, id = n, key
				}
			}
		}
		p.mu.Unlock()
		if id != "" {
			_ = p.SpeedTest(ctx, id, endpoint)
		}
	}
}
