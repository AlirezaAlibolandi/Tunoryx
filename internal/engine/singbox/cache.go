package singbox

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

var ErrOutboundCapacity = errors.New("outbound capacity exhausted")

type cachedOutbound struct {
	dial  func(context.Context, string) (net.Conn, error)
	owner io.Closer
	refs  int
	last  time.Time
}
type outboundCache struct {
	mu      sync.Mutex
	entries map[string]*cachedOutbound
	max     int
	ttl     time.Duration
	closed  bool
}

func newOutboundCache(ctx context.Context, max int, ttl time.Duration) *outboundCache {
	c := &outboundCache{entries: map[string]*cachedOutbound{}, max: max, ttl: ttl}
	go func() {
		t := time.NewTicker(ttl)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				c.close()
				return
			case now := <-t.C:
				c.sweep(now)
			}
		}
	}()
	return c
}
func (c *outboundCache) sweep(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.entries {
		if e.refs == 0 && now.Sub(e.last) >= c.ttl {
			delete(c.entries, k)
			e.owner.Close()
		}
	}
}
func (c *outboundCache) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for k, e := range c.entries {
		if e.refs == 0 {
			delete(c.entries, k)
			e.owner.Close()
		}
	}
}
func (c *outboundCache) acquire(ctx context.Context, key string, create func() (*cachedOutbound, error)) (*cachedOutbound, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.closed {
		return nil, errors.New("outbound cache closed")
	}
	if e := c.entries[key]; e != nil {
		e.refs++
		return e, nil
	}
	for len(c.entries) >= c.max {
		var oldest *cachedOutbound
		var victim string
		for k, e := range c.entries {
			if e.refs == 0 && (oldest == nil || e.last.Before(oldest.last)) {
				oldest, victim = e, k
			}
		}
		if oldest == nil {
			return nil, ErrOutboundCapacity
		}
		delete(c.entries, victim)
		oldest.owner.Close()
	}
	e, err := create()
	if err != nil {
		return nil, err
	}
	e.refs = 1
	e.last = time.Now()
	c.entries[key] = e
	return e, nil
}
func (c *outboundCache) release(key string, e *cachedOutbound, failed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries[key] != e || e.refs == 0 {
		return
	}
	e.refs--
	e.last = time.Now()
	if e.refs == 0 && (failed || c.closed || len(c.entries) > c.max) {
		delete(c.entries, key)
		e.owner.Close()
	}
}

type releaseCloser func()

func (f releaseCloser) Close() error { f(); return nil }

func (c *outboundCache) resize(limit int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.max = max(1, limit)
	for len(c.entries) > c.max {
		var oldest *cachedOutbound
		var key string
		for k, e := range c.entries {
			if e.refs == 0 && (oldest == nil || e.last.Before(oldest.last)) {
				oldest, key = e, k
			}
		}
		if oldest == nil {
			return
		}
		delete(c.entries, key)
		oldest.owner.Close()
	}
}
