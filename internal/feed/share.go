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
	bad := errors.New("unsupported vmess link")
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
		if !strings.Contains(" v ps add port id aid scy net type host path tls sni ", " "+k+" ") {
			return n, bad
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
 n.Country = FlagCountry(v["ps"])
	port, e := strconv.ParseUint(v["port"], 10, 16)
	if e != nil || port == 0 || v["id"] == "" || v["add"] == "" || (v["type"] != "" && v["type"] != "none") {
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
		cfg["tls"] = map[string]any{"enabled": true, "server_name": name}
	} else if v["tls"] != "" && v["tls"] != "none" || v["sni"] != "" {
		return n, bad
	}
	switch v["net"] {
	case "", "tcp":
		if v["host"] != "" || v["path"] != "" {
			return n, bad
		}
	case "ws":
		tr := map[string]any{"type": "ws", "path": v["path"]}
		if v["host"] != "" {
			tr["headers"] = map[string]string{"Host": v["host"]}
		}
		cfg["transport"] = tr
	default:
		return n, bad
	}
	b, _ := json.Marshal(cfg)
	return Native(b)
}
func ssLink(u *url.URL) (Node, error) {
	var n Node
	bad := errors.New("unsupported shadowsocks link")
	if u.User == nil || u.RawQuery != "" || u.Hostname() == "" {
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
