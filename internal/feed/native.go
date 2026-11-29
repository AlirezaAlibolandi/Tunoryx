package feed

import (
	"encoding/json"
	"errors"
	"strings"
)

func Native(raw json.RawMessage) (Node, error) {
	var n Node
	var m map[string]json.RawMessage
	bad := errors.New("unsupported native outbound")
	if json.Unmarshal(raw, &m) != nil {
		return n, bad
	}
	if json.Unmarshal(m["type"], &n.Type) != nil || json.Unmarshal(m["server"], &n.Host) != nil || n.Host == "" || json.Unmarshal(m["server_port"], &n.Port) != nil || n.Port == 0 {
		return n, bad
	}
	var tag string
 _ = json.Unmarshal(m["tag"], &tag)
 n.Country = FlagCountry(tag)
 common := map[string]string{"http": "username password tls", "socks": "username password version", "vless": "uuid flow packet_encoding tls transport", "vmess": "uuid security alter_id global_padding authenticated_length tls transport", "trojan": "password tls transport", "shadowsocks": "method password", "hysteria": "up_mbps down_mbps auth auth_str tls", "hysteria2": "password up_mbps down_mbps tls", "tuic": "uuid password congestion_control zero_rtt_handshake tls"}
	allowed, ok := common[n.Type]
	if !ok {
		return n, bad
	}
	for _, k := range []string{"server", "server_port", "type", "tag"} {
		delete(m, k)
	}
	for k, v := range m {
		if !strings.Contains(" "+allowed+" ", " "+k+" ") {
			return n, bad
		}
		switch k {
		case "tls":
			var opts map[string]json.RawMessage
			if json.Unmarshal(v, &opts) != nil {
				return n, bad
			}
			for key := range opts {
				if !strings.Contains(" enabled server_name alpn min_version max_version insecure utls ", " "+key+" ") {
					return n, bad
				}
			}
			if _, exists := opts["server_name"]; !exists {
				opts["server_name"], _ = json.Marshal(n.Host)
			}
			m[k], _ = json.Marshal(opts)
		case "transport":
			var opts map[string]json.RawMessage
			if json.Unmarshal(v, &opts) != nil {
				return n, bad
			}
			var typ string
			json.Unmarshal(opts["type"], &typ)
			fields := map[string]string{"ws": "path headers", "grpc": "service_name", "httpupgrade": "host path headers", "http": "host path method headers", "quic": ""}
			keys, ok := fields[typ]
			if !ok {
				return n, bad
			}
			for key := range opts {
				if key != "type" && !strings.Contains(" "+keys+" ", " "+key+" ") {
					return n, bad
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
	return n, nil
}
