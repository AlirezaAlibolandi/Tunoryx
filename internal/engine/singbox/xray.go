package singbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/proxy"
	"tunoryx/internal/feed"
)

var ErrXrayUnavailable = errors.New("Xray executable unavailable: install xray beside Tunoryx or on PATH")

type xrayProcess struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func (p *xrayProcess) Close() error {
	p.cmd.Process.Kill()
	<-p.done
	return nil
}

func (r *Runtime) xray(n feed.Node, server string) (*cachedOutbound, error) {
	binary, err := exec.LookPath("xray")
	if err != nil {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		name := "xray"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		binary, err = exec.LookPath(filepath.Join(filepath.Dir(exe), name))
		if err != nil {
			return nil, ErrXrayUnavailable
		}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	addr := listener.Addr().String()
	listener.Close()
	password := rand.Text()
	user := map[string]any{"id": n.User, "encryption": "none", "flow": n.Flow}
	if n.Encryption != "" {
		user["encryption"] = n.Encryption
	}
	stream := map[string]any{"network": "tcp"}
	if n.Transport == "xhttp" {
		settings := map[string]any{"path": n.Path, "host": n.Header, "mode": n.Mode}
		if n.Extra != "" {
			settings["extra"] = json.RawMessage(n.Extra)
		}
		stream["network"], stream["xhttpSettings"] = "xhttp", settings
	} else if n.Transport != "" {
		stream["network"] = n.Transport
		switch n.Transport {
		case "grpc":
			stream["grpcSettings"] = map[string]any{"serviceName": n.Service, "authority": n.Authority}
		case "ws", "httpupgrade":
			stream[n.Transport+"Settings"] = map[string]any{"path": n.Path, "host": n.Header}
		default:
			return nil, errors.New("unsupported Xray transport")
		}
	} else if n.TCPHeader == "http" {
		request := map[string]any{}
		if n.Header != "" {
			request["headers"] = map[string]any{"Host": strings.Split(n.Header, ",")}
		}
		if n.Path != "" {
			request["path"] = strings.Split(n.Path, ",")
		}
		stream["tcpSettings"] = map[string]any{"header": map[string]any{"type": "http", "request": request}}
	}
	if n.Mask != "" {
		stream["finalmask"] = json.RawMessage(n.Mask)
	}
	if n.Reality {
		stream["security"] = "reality"
		stream["realitySettings"] = map[string]any{"serverName": n.SNI, "fingerprint": n.Fingerprint, "publicKey": n.PublicKey, "shortId": n.ShortID, "spiderX": n.SpiderX}
	} else if n.TLS {
		stream["security"] = "tls"
		tls := map[string]any{"serverName": n.SNI, "fingerprint": n.Fingerprint, "allowInsecure": n.Insecure}
		if n.CertPin != "" {
			tls["pinnedPeerCertSha256"] = n.CertPin
		}
		if n.ALPN != "" {
			tls["alpn"] = strings.Split(n.ALPN, ",")
		}
		stream["tlsSettings"] = tls
	}
	in := map[string]any{"listen": "127.0.0.1", "port": port, "protocol": "socks", "settings": map[string]any{"auth": "password", "accounts": []any{map[string]string{"user": "tunoryx", "pass": password}}}}
	out := map[string]any{"protocol": "vless", "settings": map[string]any{"vnext": []any{map[string]any{"address": server, "port": n.Port, "users": []any{user}}}}, "streamSettings": stream}
	if n.Type == "trojan" {
		out["protocol"] = "trojan"
		out["settings"] = map[string]any{"servers": []any{map[string]any{"address": server, "port": n.Port, "password": n.User}}}
	}
	config, err := json.Marshal(map[string]any{"inbounds": []any{in}, "outbounds": []any{out}})
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(r.ctx, binary, "run", "-config", "stdin:", "-format", "json")
	cmd.Stdin = bytes.NewReader(config)
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	process := &xrayProcess{cmd, make(chan struct{})}
	go func() { cmd.Wait(); close(process.done) }()
	dialer, err := proxy.SOCKS5("tcp", addr, &proxy.Auth{User: "tunoryx", Password: password}, &net.Dialer{})
	if err != nil {
		process.Close()
		return nil, err
	}
	return &cachedOutbound{owner: process, dial: func(ctx context.Context, dest string) (net.Conn, error) {
		start := time.Now()
		for {
			conn, err := dialer.(proxy.ContextDialer).DialContext(ctx, "tcp", dest)
			if err == nil {
				return conn, nil
			}
			if !errors.Is(err, syscall.ECONNREFUSED) || time.Since(start) > 2*time.Second {
				return nil, err
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-process.done:
				return nil, errors.New("Xray exited during connection")
			case <-time.After(40 * time.Millisecond):
			}
		}
	}}, nil
}
