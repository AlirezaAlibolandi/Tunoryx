package singbox

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/certificate"
	"github.com/sagernet/sing-box/adapter/endpoint"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/adapter/outbound"
	services "github.com/sagernet/sing-box/adapter/service"
	"github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/dns/transport/local"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/direct"
	proxyhttp "github.com/sagernet/sing-box/protocol/http"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
)

func TestEmbeddedHTTPConnect(t *testing.T) { checkTunnel(t, true) }
func TestRegistryHTTPConnect(t *testing.T) { checkTunnel(t, false) }
func checkTunnel(t *testing.T, full bool) {
	t.Helper()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != "example.invalid:443" {
			http.Error(w, "unexpected request", 400)
			return
		}
		c, b, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		if _, err = b.WriteString("HTTP/1.1 200 OK\r\n\r\n"); err != nil {
			t.Error(err)
			return
		}
		if err = b.Flush(); err != nil {
			t.Error(err)
			return
		}
		var data [4]byte
		if _, err = io.ReadFull(b, data[:]); err != nil {
			t.Error(err)
			return
		}
		if _, err = c.Write(data[:]); err != nil {
			t.Error(err)
		}
	}))
	defer proxy.Close()
	registry := outbound.NewRegistry()
	direct.RegisterOutbound(registry)
	proxyhttp.RegisterOutbound(registry)
	transports := dns.NewTransportRegistry()
	local.RegisterTransport(transports)
	ctx := box.Context(service.ContextWithDefaultRegistry(context.Background()), inbound.NewRegistry(), registry, endpoint.NewRegistry(), transports, services.NewRegistry(), certificate.NewRegistry())
	var router adapter.Router
	logger := log.NewNOPFactory().NewLogger("spike")
	if full {
		runtime, err := box.New(box.Options{Context: ctx})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := runtime.Close(); err != nil {
				t.Error(err)
			}
		}()
		if err = runtime.Start(); err != nil {
			t.Fatal(err)
		}
		router = runtime.Router()
		logger = runtime.LogFactory().NewLogger("spike")
	}
	addr := proxy.Listener.Addr().(*net.TCPAddr)
	outbound, err := registry.CreateOutbound(ctx, router, logger, "local", "http", &option.HTTPOutboundOptions{ServerOptions: option.ServerOptions{Server: addr.IP.String(), ServerPort: uint16(addr.Port)}})
	if err != nil {
		t.Fatal(err)
	}
	if closer, ok := outbound.(io.Closer); ok {
		defer closer.Close()
	}
	t.Run("concurrent", func(t *testing.T) {
		for i := 0; i < 8; i++ {
			t.Run("dial", func(t *testing.T) {
				t.Parallel()
				deadline := time.Now().Add(4 * time.Second)
				ctx, cancel := context.WithDeadline(ctx, deadline)
				defer cancel()
				conn, err := outbound.DialContext(ctx, "tcp", M.ParseSocksaddr("example.invalid:443"))
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				if err = conn.SetDeadline(deadline); err != nil {
					t.Fatal(err)
				}
				if _, err = conn.Write([]byte("ping")); err != nil {
					t.Fatal(err)
				}
				var data [4]byte
				if _, err = io.ReadFull(conn, data[:]); err != nil || string(data[:]) != "ping" {
					t.Fatalf("echo %q: %v", data, err)
				}
			})
		}
	})
}

func BenchmarkHTTPOutboundCreation(b *testing.B) {
	registry := outbound.NewRegistry()
	proxyhttp.RegisterOutbound(registry)
	ctx := service.ContextWithDefaultRegistry(context.Background())
	logger := log.NewNOPFactory().NewLogger("bench")
	opts := &option.HTTPOutboundOptions{ServerOptions: option.ServerOptions{Server: "127.0.0.1", ServerPort: 8080}}
	b.ReportAllocs()
	for b.Loop() {
		out, err := registry.CreateOutbound(ctx, nil, logger, "bench", "http", opts)
		if err != nil {
			b.Fatal(err)
		}
		if closer, ok := out.(io.Closer); ok {
			if err = closer.Close(); err != nil {
				b.Fatal(err)
			}
		}
	}
}
