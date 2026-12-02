package gateway

import (
	"sort"
	"tunoryx/internal/feed"
)

func (p *Pool) HealthyShareNodes() []feed.Node {
	p.mu.Lock()
	type item struct {
		id   string
		node feed.Node
	}
	items := make([]item, 0, len(p.nodes))
	for id, n := range p.nodes {
		if p.freshLocked(n) && n.restoredUntil.IsZero() {
			items = append(items, item{id, n.node})
		}
	}
	p.mu.Unlock()
	sort.Slice(items, func(i, j int) bool { return items[i].id < items[j].id })
	out := make([]feed.Node, 0, len(items))
	for _, v := range items {
		out = append(out, v.node)
	}
	return out
}
