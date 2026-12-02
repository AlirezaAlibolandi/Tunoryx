package gateway

import (
	"testing"
	"time"
	"tunoryx/internal/feed"
)

func TestHealthyShareNodes(t *testing.T) {
	p, a, b := failoverPool()
	if got := p.HealthyShareNodes(); len(got) != 2 {
		t.Fatal(len(got))
	}
	for _, mutate := range []func(*entry){func(n *entry) { n.sourceDisabled = true }, func(n *entry) { n.suspect = true }, func(n *entry) { n.failures = 1 }, func(n *entry) { n.verified = time.Now().Add(-24 * time.Hour) }, func(n *entry) { n.restoredUntil = time.Now().Add(time.Minute) }} {
		original := *a
		mutate(a)
		got := p.HealthyShareNodes()
		if len(got) != 1 || got[0] != b.node {
			t.Fatal("unhealthy or restored configuration exposed")
		}
		*a = original
	}
	got := p.HealthyShareNodes()
	got[0] = feed.Node{}
	if len(p.HealthyShareNodes()) != 2 {
		t.Fatal("snapshot mutated pool")
	}
}
