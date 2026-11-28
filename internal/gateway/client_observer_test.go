package gateway

import (
	"context"
	"net"
	"testing"
	"tunoryx/internal/feed"
)

func TestConnectionObserverReceivesSelectedExit(t *testing.T) {
	p, a, _ := failoverPool()
	p.engine = dialFunc(func(context.Context, feed.Node, string, string) (net.Conn, error) {
		c, peer := net.Pipe()
		t.Cleanup(func() { peer.Close() })
		return c, nil
	})
	var seen []Connection
	ctx := WithConnectionObserver(context.Background(), func(c Connection) { seen = append(seen, c) })
	c, done, e := p.Connect(ctx, "target.test:443")
	if e != nil {
		t.Fatal(e)
	}
	defer done()
	defer c.Close()
	if len(seen) != 1 || seen[0].IP != a.ip.String() || seen[0].ProxyID != a.node.Key() {
		t.Fatal(seen)
	}
}
