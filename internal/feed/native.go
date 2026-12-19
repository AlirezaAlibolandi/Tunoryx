package feed

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

func Native(raw json.RawMessage) (Node, error) {
	var n Node
	var m map[string]json.RawMessage
	bad := errors.New("Invalid outbound configuration")
	if json.Unmarshal(raw, &m) != nil {
		return n, bad
	}
	if json.Unmarshal(m["type"], &n.Type) != nil || n.Type == "" {
		return n, errors.New("Missing protocol")
	}
	if json.Unmarshal(m["server"], &n.Host) != nil || strings.TrimSpace(n.Host) == "" {
		return n, errors.New("Missing server address")
	}
	if json.Unmarshal(m["server_port"], &n.Port) != nil || n.Port == 0 {
		return n, errors.New("Invalid server port")
	}
	var tag string
	_ = json.Unmarshal(m["tag"], &tag)
	n.Country = FlagCountry(tag)
	common := map[string]string{"http": "username password tls", "socks": "username password version", "vless": "uuid flow packet_encoding tls transport", "vmess": "uuid security alter_id global_padding authenticated_length tls transport", "trojan": "password tls transport", "shadowsocks": "method password", "hysteria": "up_mbps down_mbps auth auth_str tls", "hysteria2": "password up_mbps down_mbps tls obfs", "tuic": "uuid password congestion_control zero_rtt_handshake tls"}
	allowed, ok := common[n.Type]
	if !ok {
		return n, errors.New("Unsupported protocol")
	}
	required := map[string][]string{"vless": {"uuid"}, "vmess": {"uuid"}, "trojan": {"password"}, "shadowsocks": {"method", "password"}, "tuic": {"uuid", "password"}}
	for _, key := range required[n.Type] {
		var value string
		if json.Unmarshal(m[key], &value) != nil || strings.TrimSpace(value) == "" {
			return n, errors.New("Missing or invalid " + key)
		}
	}
	for _, k := range []string{"server", "server_port", "type", "tag"} {
		delete(m, k)
	}
	for k, v := range m {
		if !slices.Contains(strings.Fields(allowed), k) {
			return n, errors.New("Unsupported outbound field")
		}
		switch k {
		case "tls":
			var opts map[string]json.RawMessage
			if json.Unmarshal(v, &opts) != nil || opts == nil {
				return n, errors.New("Invalid TLS options")
			}
			for key := range opts {
				if !slices.Contains(strings.Fields("enabled server_name alpn min_version max_version insecure utls reality"), key) {
					return n, errors.New("Unsupported TLS field")
				}
			}
			if reality, ok := opts["reality"]; ok {
				var r struct {
					Enabled   bool
					PublicKey string `json:"public_key"`
					ShortID   string `json:"short_id"`
				}
				d := json.NewDecoder(strings.NewReader(string(reality)))
				d.DisallowUnknownFields()
				if string(reality) == "null" || d.Decode(&r) != nil {
					return n, errors.New("Invalid REALITY options")
				}
				if r.Enabled {
					if string(opts["enabled"]) != "true" || r.PublicKey == "" {
						return n, errors.New("Invalid TLS or REALITY options")
					}
					if _, ok := opts["utls"]; !ok {
						opts["utls"] = json.RawMessage(`{"enabled":true,"fingerprint":"chrome"}`)
					}
				}
			}
			if _, exists := opts["server_name"]; !exists {
				opts["server_name"], _ = json.Marshal(n.Host)
			}
			m[k], _ = json.Marshal(opts)
		case "transport":
			var opts map[string]json.RawMessage
			if json.Unmarshal(v, &opts) != nil || opts == nil {
				return n, bad
			}
			var typ string
			json.Unmarshal(opts["type"], &typ)
			fields := map[string]string{"ws": "path headers max_early_data early_data_header_name", "grpc": "service_name", "httpupgrade": "host path headers", "http": "host path method headers", "quic": ""}
			keys, ok := fields[typ]
			if !ok {
				return n, errors.New("Unsupported transport")
			}
			for key := range opts {
				if key != "type" && !slices.Contains(strings.Fields(keys), key) {
					return n, errors.New("Unsupported transport field")
				}
			}
		}
	}
	var normalized map[string]any
	b, _ := json.Marshal(m)
	if json.Unmarshal(b, &normalized) != nil {
		return n, bad
	}
	b, _ = json.Marshal(normalized)
	n.Options = string(b)
	n.Host = strings.ToLower(n.Host)
	_, err := n.OutboundOptions(n.Host)
	return n, err
}
