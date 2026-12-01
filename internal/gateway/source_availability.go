package gateway

import (
	"container/heap"
	"time"
)

func (p *Pool) SetSourceDisabled(disabled map[string]bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, n := range p.nodes {
		next := disabled[id]
		if n.sourceDisabled == next {
			continue
		}
		n.sourceDisabled = next
		n.generation++
		p.checkpointDirty = true
		if next {
			if n.queueIndex > 0 {
				heap.Remove(&p.queue, n.queueIndex-1)
			}
		} else {
			n.suspect = n.ip.IsValid()
			n.next = time.Now()
			if !n.checking {
				p.enqueueLocked(n)
			}
		}
	}
}
