package singbox

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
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
	"strings"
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
	if n.Transport == "xhttp" || n.SpiderX != "" {
		return r.xray(n, server)
	}
	cfg := map[string]any{"server": server, "server_port": n.Port}
	var opts any
	switch n.Type {
	case "vmess":
		opts = &option.VMessOutboundOptions{}
	case "shadowsocks":
		opts = &option.ShadowsocksOutboundOptions{}
	case "hysteria":
		opts = &option.HysteriaOutboundOptions{}
	case "hysteria2":
		opts = &option.Hysteria2OutboundOptions{}
	case "tuic":
		opts = &option.TUICOutboundOptions{}
	case "http":
		opts = &option.HTTPOutboundOptions{}
	case "socks":
		opts = &option.SOCKSOutboundOptions{}
	case "trojan":
		opts = &option.TrojanOutboundOptions{}
		cfg["password"] = n.User
	case "vless":
		opts = &option.VLESSOutboundOptions{}
		cfg["uuid"] = n.User
		cfg["flow"] = n.Flow
		if n.PacketEncoding != "" {
			cfg["packet_encoding"] = n.PacketEncoding
		}
	}
	if opts == nil {
		return nil, errors.New("unsupported outbound")
	}
	if n.Type == "http" || n.Type == "socks" {
		cfg["username"] = n.User
		cfg["password"] = n.Password
	}
	if n.TLS {
		tls := map[string]any{"enabled": true, "server_name": n.SNI}
		if n.ALPN != "" {
			tls["alpn"] = strings.Split(n.ALPN, ",")
		}
		if n.Insecure {
			tls["insecure"] = true
		}
		if n.Reality {
			tls["reality"] = map[string]any{"enabled": true, "public_key": n.PublicKey, "short_id": n.ShortID}
		}
		if n.Fingerprint != "" {
			tls["utls"] = map[string]any{"enabled": true, "fingerprint": n.Fingerprint}
		}
		cfg["tls"] = tls
	}
	if n.Transport != "" {
		tr := map[string]any{"type": n.Transport}
		if n.Transport == "grpc" {
			tr["service_name"] = n.Service
		} else {
			tr["path"] = n.Path
			if n.Header != "" {
				if n.Transport == "ws" {
					tr["headers"] = map[string]string{"Host": n.Header}
				} else {
					tr["host"] = n.Header
				}
			}
		}
		cfg["transport"] = tr
	}
	if n.Options != "" {
		cfg = map[string]any{}
		if err := json.Unmarshal([]byte(n.Options), &cfg); err != nil {
			return nil, err
		}
		cfg["server"] = server
		cfg["server_port"] = n.Port
	}
	if tls, ok := cfg["tls"].(map[string]any); ok {
		if name, _ := tls["server_name"].(string); name == "" {
			tls["server_name"] = n.Host
		}
	}
	data, e := json.Marshal(cfg)
	if e != nil {
		return nil, e
	}
	if e = json.Unmarshal(data, opts); e != nil {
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
