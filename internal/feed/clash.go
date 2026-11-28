package feed

import (
	"encoding/json"
	"errors"
	"gopkg.in/yaml.v3"
	"strings"
)

func Clash(text string) ([]Node, int, error) {
	var doc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if e := yaml.Unmarshal([]byte(text), &doc); e != nil {
		return nil, 0, e
	}
	var nodes []Node
	bad := 0
	for _, m := range doc.Proxies {
		n, e := clashNode(m)
		if e != nil {
			bad++
		} else {
			name, _ := m["name"].(string)
 n.Country = FlagCountry(name)
 nodes = append(nodes, n)
		}
	}
	return nodes, bad, nil
}
func clashNode(m map[string]any) (Node, error) {
	var n Node
	bad := errors.New("unsupported clash proxy")
	typ, _ := m["type"].(string)
	if typ == "ss" {
		typ = "shadowsocks"
	}
	if typ == "socks5" {
		typ = "socks"
	}
	cfg := map[string]any{"type": typ}
	tls := map[string]any{}
	transport := map[string]any{}
	for k, v := range m {
		switch k {
		case "type", "name":
		case "udp":
			if _, ok := v.(bool); !ok {
				return n, bad
			}
		case "server", "uuid", "username", "password", "flow":
			cfg[k] = v
		case "port":
			cfg["server_port"] = v
		case "alterId":
			cfg["alter_id"] = v
		case "cipher":
			if typ == "vmess" {
				cfg["security"] = v
			} else {
				cfg["method"] = v
			}
		case "tls":
			tls["enabled"] = v
		case "servername", "sni":
			tls["server_name"] = v
		case "alpn":
			tls["alpn"] = v
		case "skip-cert-verify":
			if v != false {
				return n, bad
			}
		case "network":
			if v != "tcp" {
				transport["type"] = v
			}
		case "ws-opts":
			opts, ok := v.(map[string]any)
			if !ok {
				return n, bad
			}
			for key, val := range opts {
				if key != "path" && key != "headers" {
					return n, bad
				}
				transport[key] = val
			}
		default:
			return n, bad
		}
	}
	if typ == "trojan" || typ == "hysteria2" || typ == "tuic" {
		if _, ok := tls["enabled"]; !ok {
			tls["enabled"] = true
		}
	}
	if len(tls) > 0 {
		cfg["tls"] = tls
	}
	if len(transport) > 0 {
		cfg["transport"] = transport
	}
	b, e := json.Marshal(cfg)
	if e != nil {
		return n, e
	}
	return Native(b)
}
func IsClash(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), "proxies:") || strings.Contains(text, "\nproxies:")
}
