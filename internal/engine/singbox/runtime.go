package singbox

import (
	"context"

	"errors"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/log"

	"github.com/sagernet/sing-box/protocol/http"
	"github.com/sagernet/sing-box/protocol/hysteria"
	"github.com/sagernet/sing-box/protocol/hysteria2"
	"github.com/sagernet/sing-box/protocol/shadowsocks"
	"github.com/sagernet/sing-box/protocol/socks"
	"github.com/sagernet/sing-box/protocol/trojan"
	"github.com/sagernet/sing-box/protocol/tuic"
	"github.com/sagernet/sing-box/protocol/vless"
	"github.com/sagernet/sing-box/protocol/vmess"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
	"io"
	"net"

	"sync"
	"time"
	"tunoryx/internal/feed"
)

type Runtime struct {
	r     *outbound.Registry
	ctx   context.Context
	cache *outboundCache
}

func New(ctx context.Context) *Runtime {
	r := outbound.NewRegistry()
	tuic.RegisterOutbound(r)
	hysteria2.RegisterOutbound(r)
	hysteria.RegisterOutbound(r)
	shadowsocks.RegisterOutbound(r)
	vmess.RegisterOutbound(r)
	http.RegisterOutbound(r)
	socks.RegisterOutbound(r)
	vless.RegisterOutbound(r)
	trojan.RegisterOutbound(r)
	return &Runtime{r: r, ctx: service.ContextWithDefaultRegistry(ctx), cache: newOutboundCache(ctx, 128, 2*time.Minute)}
}

type ownedConn struct {
	net.Conn
	once  sync.Once
	err   error
	owner io.Closer
}

func (c *ownedConn) Close() error {
	c.once.Do(func() {
		c.err = c.Conn.Close()
		if c.owner != nil {
			c.owner.Close()
		}
	})
	return c.err
}
func (r *Runtime) Dial(ctx context.Context, n feed.Node, server, dest string) (net.Conn, error) {
	key := n.Key() + "|" + server
	e, err := r.cache.acquire(ctx, key, func() (*cachedOutbound, error) { return r.create(n, server) })
	if err != nil {
		return nil, err
	}
	c, err := e.dial(ctx, dest)
	if err != nil || c == nil {
		if c != nil {
			c.Close()
		}
		r.cache.release(key, e, err != nil && ctx.Err() == nil)
		if err == nil {
			err = errors.New("empty outbound connection")
		}
		return nil, err
	}
	return &ownedConn{Conn: c, owner: releaseCloser(func() { r.cache.release(key, e, false) })}, nil
}
func (r *Runtime) create(n feed.Node, server string) (*cachedOutbound, error) {
	if n.Engine() == feed.EngineXray {
		return r.xray(n, server)
	}
	opts, e := n.OutboundOptions(server)
	if e != nil {
		return nil, e
	}
	o, e := r.r.CreateOutbound(r.ctx, nil, log.NewNOPFactory().NewLogger("tunoryx"), n.Key(), n.Type, opts)
	if e != nil {
		return nil, e
	}
	scope := adapter.NewScope(r.ctx, log.NewNOPFactory().NewLogger("scope"))
	if component, ok := o.(adapter.Lifecycle); ok {
		for _, stage := range adapter.ListStartStages {
			if err := scope.Start("outbound", component, stage); err != nil {
				scope.Close()
				return nil, err
			}
		}
	} else if closer, ok := o.(io.Closer); ok {
		scope.Add(closer.Close)
	}
	return &cachedOutbound{owner: scope, dial: func(ctx context.Context, dest string) (net.Conn, error) {
		return o.DialContext(ctx, "tcp", M.ParseSocksaddr(dest))
	}}, nil
}

func (c *ownedConn) CloseWrite() error {
	if h, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return h.CloseWrite()
	}
	return nil
}

func (r *Runtime) SetCacheCapacity(limit int) { r.cache.resize(limit) }
