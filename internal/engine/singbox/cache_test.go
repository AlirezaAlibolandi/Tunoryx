package singbox

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type countCloser struct{ closed atomic.Int32 }

func (c *countCloser) Close() error { c.closed.Add(1); return nil }
func TestCacheReuseAndBoundedEviction(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cache := newOutboundCache(ctx, 1, time.Minute)
	owner := &countCloser{}
	var builds atomic.Int32
	makeEntry := func() (*cachedOutbound, error) { builds.Add(1); return &cachedOutbound{owner: owner}, nil }
	first, e := cache.acquire(ctx, "a", makeEntry)
	if e != nil {
		t.Fatal(e)
	}
	second, e := cache.acquire(ctx, "a", makeEntry)
	if e != nil || first != second || builds.Load() != 1 {
		t.Fatal(e)
	}
	if _, e = cache.acquire(ctx, "b", makeEntry); !errors.Is(e, ErrOutboundCapacity) {
		t.Fatal(e)
	}
	cache.release("a", first, false)
	cache.sweep(time.Now().Add(time.Hour))
	if owner.closed.Load() != 0 {
		t.Fatal("active outbound closed")
	}
	cache.release("a", second, false)
	cache.sweep(time.Now().Add(time.Hour))
	if owner.closed.Load() != 1 {
		t.Fatal("idle outbound not closed")
	}
}
func TestCacheConcurrentAcquireAndShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cache := newOutboundCache(ctx, 4, time.Minute)
	owner := &countCloser{}
	var builds atomic.Int32
	makeEntry := func() (*cachedOutbound, error) { builds.Add(1); return &cachedOutbound{owner: owner}, nil }
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e, err := cache.acquire(ctx, "a", makeEntry)
			if err != nil {
				t.Error(err)
				return
			}
			cache.release("a", e, false)
		}()
	}
	wg.Wait()
	if builds.Load() != 1 {
		t.Fatal(builds.Load())
	}
	held, err := cache.acquire(ctx, "a", makeEntry)
	if err != nil {
		t.Fatal(err)
	}
	cache.close()
	if owner.closed.Load() != 0 {
		t.Fatal("active resource closed")
	}
	cache.release("a", held, false)
	if owner.closed.Load() != 1 {
		t.Fatal("resource leak")
	}
	if _, e := cache.acquire(ctx, "a", makeEntry); e == nil {
		t.Fatal("closed cache accepted acquisition")
	}
}
