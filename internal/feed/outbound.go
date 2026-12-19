package feed

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sagernet/sing-box/option"
	"strings"
)

func (n Node) OutboundOptions(server string) (any, error) {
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
			if n.Transport == "ws" {
				if n.EarlyData > 0 {
					tr["max_early_data"] = n.EarlyData
				}
				if n.EarlyDataHeader != "" {
					tr["early_data_header_name"] = n.EarlyDataHeader
				}
			}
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
		if err := json.Unmarshal([]byte(n.Options), &cfg); err != nil || cfg == nil {
			return nil, errors.New("Invalid outbound options")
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
		return nil, errors.New("Invalid outbound field type")
	}
	if e = json.Unmarshal(data, opts); e != nil {
		return nil, errors.New("Invalid outbound field type")
	}
	return opts, nil
}
func (n Node) ImportKey() string {
	if n.Engine() == EngineXray {
		return n.Key()
	}
	opts, err := n.OutboundOptions(n.Host)
	if err != nil {
		return n.Key()
	}
	data, err := json.Marshal(opts)
	if err != nil {
		return n.Key()
	}
	return fmt.Sprintf("%s:%x", n.Type, sha256.Sum256(data))
}
