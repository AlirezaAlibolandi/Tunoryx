package feed

import (
	"encoding/json"
	"errors"
	"gopkg.in/yaml.v3"
	"strings"
)

func Clash(text string) ([]Node, int, error) {
	nodes, rejected, err := ClashDetailed(text)
	return nodes, len(rejected), err
}

func ClashDetailed(text string) ([]Node, []int, error) {
	nodes, issues, err := ClashIssues(text)
	indexes := make([]int, 0, len(issues))
	for _, issue := range issues {
		indexes = append(indexes, issue.Position)
	}
	return nodes, indexes, err
}

type ClashIssue struct {
	Position         int
	Protocol, Reason string
}

func ClashIssues(text string) ([]Node, []ClashIssue, error) {
	var doc struct {
		Proxies []yaml.Node `yaml:"proxies"`
	}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, nil, errors.New("Invalid Clash document")
	}
	var nodes []Node
	var issues []ClashIssue
	for i, raw := range doc.Proxies {
		var m map[string]any
		if err := raw.Decode(&m); err != nil || m == nil {
			issues = append(issues, ClashIssue{i + 1, "unknown", "Invalid Clash proxy"})
			continue
		}
		n, err := clashNode(m)
		if err != nil {
			typ, _ := m["type"].(string)
			issues = append(issues, ClashIssue{i + 1, typ, err.Error()})
			continue
		}
		name, _ := m["name"].(string)
		n.Country = FlagCountry(name)
		nodes = append(nodes, n)
	}
	return nodes, issues, nil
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
		case "client-fingerprint":
			tls["utls"] = map[string]any{"enabled": true, "fingerprint": v}
		case "reality-opts":
			r, ok := v.(map[string]any)
			if !ok {
				return n, errors.New("Invalid REALITY options")
			}
			settings := map[string]any{"enabled": true}
			for key, val := range r {
				switch key {
				case "public-key":
					settings["public_key"] = val
				case "short-id":
					settings["short_id"] = val
				default:
					return n, errors.New("Unsupported REALITY field")
				}
			}
			tls["reality"] = settings
		case "grpc-opts":
			opts, ok := v.(map[string]any)
			if !ok {
				return n, errors.New("Invalid gRPC options")
			}
			for key, val := range opts {
				if key != "grpc-service-name" {
					return n, errors.New("Unsupported gRPC field")
				}
				transport["service_name"] = val
			}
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
			return n, errors.New("Unsupported Clash field")
		}
	}
	if tls["reality"] != nil || typ == "trojan" || typ == "hysteria2" || typ == "tuic" {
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
