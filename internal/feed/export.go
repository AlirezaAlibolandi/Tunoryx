package feed

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"net/url"
	"strconv"
	"strings"
)

func ShareLink(n Node) (string, bool) {
	var link string
	label := "Tunoryx-" + n.Type + "-" + n.Key()[:8]
	address := net.JoinHostPort(n.Host, strconv.Itoa(int(n.Port)))
	if n.Options != "" {
		var opts struct {
			UUID     string `json:"uuid"`
			AlterID  *int   `json:"alter_id"`
			Security string `json:"security"`
			Method   string `json:"method"`
			Password string `json:"password"`
			TLS      struct {
				Enabled    bool     `json:"enabled"`
				ServerName string   `json:"server_name"`
				ALPN       []string `json:"alpn"`
				Insecure   bool     `json:"insecure"`
				UTLS       struct {
					Fingerprint string `json:"fingerprint"`
				} `json:"utls"`
			} `json:"tls"`
			Transport struct {
				Type        string            `json:"type"`
				Path        string            `json:"path"`
				ServiceName string            `json:"service_name"`
				Headers     map[string]string `json:"headers"`
			} `json:"transport"`
		}
		if json.Unmarshal([]byte(n.Options), &opts) != nil {
			return "", false
		}
		switch n.Type {
		case "shadowsocks":
			link = "ss://" + base64.RawURLEncoding.EncodeToString([]byte(opts.Method+":"+opts.Password)) + "@" + address + "#" + url.PathEscape(label)
		case "vmess":
			m := map[string]string{"v": "2", "add": n.Host, "port": strconv.Itoa(int(n.Port)), "id": opts.UUID, "net": "tcp", "ps": label}
			if opts.AlterID != nil {
				m["aid"] = strconv.Itoa(*opts.AlterID)
			}
			if opts.Security != "" {
				m["scy"] = opts.Security
			}
			if opts.TLS.Enabled {
				m["tls"] = "tls"
				m["sni"] = opts.TLS.ServerName
				m["alpn"] = strings.Join(opts.TLS.ALPN, ",")
				m["fp"] = opts.TLS.UTLS.Fingerprint
				if opts.TLS.Insecure {
					m["insecure"] = "1"
				}
			}
			switch opts.Transport.Type {
			case "":
			case "ws":
				m["net"] = "ws"
				m["path"] = opts.Transport.Path
				m["host"] = opts.Transport.Headers["Host"]
			case "grpc":
				m["net"] = "grpc"
				m["path"] = opts.Transport.ServiceName
			default:
				return "", false
			}
			b, err := json.Marshal(m)
			if err != nil {
				return "", false
			}
			link = "vmess://" + base64.StdEncoding.EncodeToString(b)
		default:
			return "", false
		}
	} else {
		u := url.URL{Scheme: n.Type, Host: address}
		q := url.Values{}
		put := func(k, v string) {
			if v != "" {
				q.Set(k, v)
			}
		}
		switch n.Type {
		case "http", "socks":
			if n.Type == "http" && n.TLS {
				u.Scheme = "https"
			}
			if n.Type == "socks" {
				u.Scheme = "socks5"
			}
			if n.User != "" || n.Password != "" {
				if n.Password != "" {
					u.User = url.UserPassword(n.User, n.Password)
				} else {
					u.User = url.User(n.User)
				}
			}
		case "vless", "trojan":
			u.User = url.User(n.User)
			if n.Type == "vless" {
				q.Set("encryption", "none")
				put("encryption", n.Encryption)
				put("headerType", n.TCPHeader)
			}
			security := "none"
			if n.TLS {
				security = "tls"
			}
			if n.Reality {
				security = "reality"
			}
			q.Set("security", security)
			transport := n.Transport
			if transport == "" {
				transport = "tcp"
			}
			q.Set("type", transport)
			for k, v := range map[string]string{"pcs": n.CertPin, "authority": n.Authority, "fp": n.Fingerprint, "pbk": n.PublicKey, "sid": n.ShortID, "sni": n.SNI, "path": n.Path, "host": n.Header, "serviceName": n.Service, "flow": n.Flow, "mode": n.Mode, "spx": n.SpiderX, "alpn": n.ALPN, "fm": n.Mask, "extra": n.Extra, "packetEncoding": n.PacketEncoding} {
				put(k, v)
			}
			if n.EarlyData > 0 {
				q.Set("ed", strconv.FormatUint(uint64(n.EarlyData), 10))
			}
			put("eh", n.EarlyDataHeader)
			if n.Insecure {
				q.Set("allowInsecure", "1")
			}
		default:
			return "", false
		}
		u.RawQuery = q.Encode()
		u.Fragment = label
		link = u.String()
	}
	parsed, err := Parse(link)
	return link, err == nil && parsed.Key() == n.Key()
}

func NativeExport(n Node) (json.RawMessage, bool) {
	if n.Options == "" {
		return nil, false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(n.Options), &m) != nil || m == nil {
		return nil, false
	}
	m["type"], _ = json.Marshal(n.Type)
	m["server"], _ = json.Marshal(n.Host)
	m["server_port"], _ = json.Marshal(n.Port)
	m["tag"], _ = json.Marshal("tunoryx-" + n.Key()[:16])
	b, err := json.Marshal(m)
	if err != nil {
		return nil, false
	}
	parsed, err := Native(b)
	return b, err == nil && parsed.Key() == n.Key()
}
