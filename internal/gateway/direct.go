package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"
)

func (p *Pool) connectDirect(ctx context.Context, destination, target string) (net.Conn, func(), error) {
	d := net.Dialer{Timeout: 10 * time.Second}
	return p.connectDirectDial(ctx, destination, target, d.DialContext)
}

func (p *Pool) connectDirectDial(ctx context.Context, destination, target string, dial func(context.Context, string, string) (net.Conn, error)) (net.Conn, func(), error) {
	host, _, err := net.SplitHostPort(destination)
	if err != nil {
		return nil, nil, err
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || !public(addr) {
		return nil, nil, errors.New("direct destination denied")
	}
	start := time.Now()
	c, err := dial(ctx, "tcp", destination)
	if err != nil {
		return nil, nil, err
	}
	var b [16]byte
	if _, err = rand.Read(b[:]); err != nil {
		c.Close()
		return nil, nil, err
	}
	id := hex.EncodeToString(b[:])
	meta, _ := ctx.Value(connectionKey{}).(connectionMeta)
	family := classifyService(target)
	tc := &trackedConn{Conn: p.accountConn(ctx, c, trafficCategory(ctx, "client_direct"))}
	a := &activeConnection{Connection: Connection{ID: id, Client: meta.Client, Kind: meta.Kind, Listener: meta.Listener, Username: meta.Username, Destination: target, Protocol: "direct", Service: family.Family, Behavior: "direct", Started: start, LatencyMS: time.Since(start).Milliseconds()}, conn: tc}
	snapshot := a.Connection
	p.mu.Lock()
	if p.connections == nil {
		p.connections = map[string]*activeConnection{}
	}
	p.connections[id] = a
	p.mu.Unlock()
	if observer, ok := ctx.Value(connectionObserverKey{}).(func(Connection)); ok {
		observer(snapshot)
	}
	return tc, sync.OnceFunc(func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if _, ok := p.connections[id]; ok {
			p.totalDown += tc.down.Load()
			p.totalUp += tc.up.Load()
			delete(p.connections, id)
		}
	}), nil
}

func ServiceFamily(target string) string    { return classifyService(target).Family }
func KnownServiceFamily(family string) bool { return family == "general" || knownServiceFamily(family) }
