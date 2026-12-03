package feed

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

func vmessLink(s string) (Node, error) {
	var n Node
	bad := errors.New("Invalid or unsupported VMess configuration")
	raw, ok := Decode(strings.TrimPrefix(strings.SplitN(s, "#", 2)[0], "vmess://"))
	if !ok {
		return n, bad
	}
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &m) != nil {
		return n, bad
	}
	v := map[string]string{}
	for k, b := range m {
		if k == "ech" || k == "pqv" {
			var value string
			if json.Unmarshal(b, &value) != nil || value != "" {
				return n, errors.New("Unsupported VMess ECH or PQV option")
			}
			continue
		}
		if !strings.Contains(" v ps name add port id aid scy net type host path tls sni alpn fp insecure pcs vcn skip-cert-verify security test_name cs dialMode ", " "+k+" ") {
			return n, errors.New("Unsupported VMess field")
		}
		if k == "skip-cert-verify" && string(b) == "true" {
			v[k] = "1"
			continue
		}
		var value string
		if json.Unmarshal(b, &value) != nil {
			var num json.Number
			if json.Unmarshal(b, &num) != nil {
				return n, bad
			}
			value = num.String()
		}
		v[k] = value
	}
	for _, key := range []string{"type", "alpn", "fp", "host", "path", "sni"} {
		if strings.EqualFold(v[key], "none") || v[key] == "---" {
			v[key] = ""
		}
	}
	if v["scy"] == "" {
		v["scy"] = v["security"]
	}
	if v["cs"] != "" || v["dialMode"] != "" || v["pcs"] != "" || v["vcn"] != "" {
		return n, bad
	}
	port, e := strconv.ParseUint(v["port"], 10, 16)
	if e != nil || port == 0 || v["id"] == "" || v["add"] == "" || (v["type"] != "" && v["net"] != "ws" && !(v["net"] == "grpc" && v["type"] == "gun")) {
		return n, bad
	}
	cfg := map[string]any{"type": "vmess", "server": v["add"], "server_port": port, "uuid": v["id"]}
	if v["aid"] != "" {
		aid, e := strconv.Atoi(v["aid"])
		if e != nil {
			return n, bad
		}
		cfg["alter_id"] = aid
	}
	if v["scy"] != "" {
		cfg["security"] = v["scy"]
	}
	if v["tls"] == "tls" {
		name := v["sni"]
		if name == "" {
			name = v["add"]
		}
		tls := map[string]any{"enabled": true, "server_name": name}
		if v["alpn"] != "" {
			tls["alpn"] = strings.Split(v["alpn"], ",")
		}
		if v["fp"] != "" {
			tls["utls"] = map[string]any{"enabled": true, "fingerprint": v["fp"]}
		}
		if v["insecure"] == "1" || v["skip-cert-verify"] == "1" {
			tls["insecure"] = true
		}
		cfg["tls"] = tls
	} else if v["tls"] != "" && v["tls"] != "none" {
		return n, bad
	}
	switch v["net"] {
	case "", "tcp", "raw":
	case "grpc":
		cfg["transport"] = map[string]any{"type": "grpc", "service_name": v["path"]}
	case "ws":
		tr := map[string]any{"type": "ws", "path": v["path"]}
		if v["host"] != "" {
			tr["headers"] = map[string]string{"Host": v["host"]}
		}
		cfg["transport"] = tr
	default:
		return n, errors.New("Unsupported transport")
	}
	b, _ := json.Marshal(cfg)
	node, err := Native(b)
	node.Country = FlagCountry(v["ps"])
	return node, err
}
func ssLink(u *url.URL) (Node, error) {
	var n Node
	bad := errors.New("Invalid or unsupported Shadowsocks configuration")
	for key, values := range u.Query() {
		if len(values) != 1 || !(key == "Telegram" || key == "type" && values[0] == "tcp" || key == "headerType" && values[0] == "none") {
			return n, bad
		}
	}
	if u.User == nil || u.Hostname() == "" {
		return n, bad
	}
	method := u.User.Username()
	pw, ok := u.User.Password()
	if !ok {
		creds, ok := Decode(method)
		if !ok {
			return n, bad
		}
		method, pw, ok = strings.Cut(creds, ":")
		if !ok {
			return n, bad
		}
	}
	port, e := strconv.ParseUint(u.Port(), 10, 16)
	if e != nil || method == "" || pw == "" {
		return n, bad
	}
	b, _ := json.Marshal(map[string]any{"type": "shadowsocks", "server": u.Hostname(), "server_port": port, "method": method, "password": pw})
	return Native(b)
}

func hysteriaLink(u *url.URL, n Node, q url.Values) (Node, error) {
	tls := map[string]any{"enabled": true}
	cfg := map[string]any{"type": "hysteria2", "server": n.Host, "server_port": n.Port, "tls": tls}
	if u.User == nil {
		return Node{}, errors.New("Missing Hysteria2 password")
	}
	pw := u.User.Username()
	if part, ok := u.User.Password(); ok {
		pw += ":" + part
	}
	if pw == "" {
		return Node{}, errors.New("Missing Hysteria2 password")
	}
	cfg["password"] = pw
	for k, values := range q {
		if len(values) != 1 {
			return Node{}, errors.New("Duplicate query parameter")
		}
		v := values[0]
		switch k {
		case "sni":
			if v != "" {
				tls["server_name"] = v
			}
		case "insecure":
			switch v {
			case "1", "true":
				tls["insecure"] = true
			case "", "0", "false":
			default:
				return Node{}, errors.New("Invalid TLS options")
			}
		case "security":
			if v != "tls" && v != "" {
				return Node{}, errors.New("Unsupported security mode")
			}
		case "obfs", "obfs-password":
			if q.Get("obfs") != "salamander" || q.Get("obfs-password") == "" {
				return Node{}, errors.New("Unsupported Hysteria2 obfuscation")
			}
			cfg["obfs"] = map[string]string{"type": "salamander", "password": q.Get("obfs-password")}
		default:
			return Node{}, errors.New("Unsupported Hysteria2 option")
		}
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return Node{}, err
	}
	return Native(raw)
}
