package gateway

import (
	"context"
	"net/netip"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"tunoryx/internal/storage"
)

func TestDurableImport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	for i := 0; i < 2; i++ {
		db, e := storage.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		p, e := New(context.Background(), db, "https://example.org", 4)
		if e != nil {
			t.Fatal(e)
		}
		a, b, e := p.Import("http://example.org:443#one\nhttp://example.org:443#two\nunsupported")
		if a != 1-i || b != 1 || e != nil || p.Stats().Nodes != 1 {
			t.Fatal(a, b, e)
		}
		db.Close()
	}
}
func TestAtomicExit(t *testing.T) {
	ip := netip.MustParseAddr("8.8.8.8")
	p := &Pool{nodes: map[string]*entry{"a": {ip: ip, verified: time.Now()}, "b": {ip: ip, verified: time.Now()}}, busy: map[netip.Addr]bool{}}
	var wg sync.WaitGroup
	winners := make(chan bool, 100)
	for range 100 {
		wg.Go(func() {
			if n, _ := p.reserve(); n != nil {
				winners <- true
			}
		})
	}
	wg.Wait()
	if len(winners) != 1 {
		t.Fatal(len(winners))
	}
}
