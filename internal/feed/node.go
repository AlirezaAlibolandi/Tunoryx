package feed

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

type Node struct {
	EarlyData                                                   uint32 `json:"earlyData,omitempty"`
	EarlyDataHeader                                             string `json:"earlyDataHeader,omitempty"`
	CertPin                                                     string `json:"certPin,omitempty"`
	Authority                                                   string `json:"authority,omitempty"`
	Encryption                                                  string `json:"encryption,omitempty"`
	TCPHeader                                                   string `json:"tcpHeader,omitempty"`
	PacketEncoding                                              string `json:"packetEncoding,omitempty"`
	ALPN                                                        string `json:"alpn,omitempty"`
	Insecure                                                    bool   `json:"insecure,omitempty"`
	Mask                                                        string `json:"mask,omitempty"`
	Mode                                                        string `json:"mode,omitempty"`
	Extra                                                       string `json:"extra,omitempty"`
	SpiderX                                                     string `json:"spiderX,omitempty"`
	Country                                                     string `json:"country,omitempty"`
	Reality                                                     bool
	PublicKey, ShortID, Fingerprint                             string
	Options                                                     string
	Type, Host                                                  string
	Port                                                        uint16
	User, Password, SNI, Transport, Path, Header, Flow, Service string
	TLS                                                         bool
}

const EngineXray = "xray"

func (n Node) Engine() string {
	if n.CertPin != "" || n.Authority != "" || n.Type == "vless" && (n.Encryption != "" || n.TCPHeader != "" || n.Transport == "xhttp" || n.Reality && n.SpiderX != "") {
		return EngineXray
	}
	return "sing-box"
}

func (n Node) Key() string {
	n.Country = ""
	b, _ := json.Marshal(n)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func Decode(s string) (string, bool) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, e := enc.DecodeString(s); e == nil {
			return string(b), true
		}
	}
	return "", false
}
func Parse(s string) (Node, error) {
	var n Node
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "\ufeff"))
	if strings.HasPrefix(s, "ss://") {
		address, fragment, _ := strings.Cut(s, "#")
		payload := strings.TrimPrefix(address, "ss://")
		if !strings.Contains(payload, "@") && !strings.Contains(payload, "?") {
			if decoded, ok := Decode(payload); ok {
				at := strings.LastIndex(decoded, "@")
				if at > 0 {
					method, password, ok := strings.Cut(decoded[:at], ":")
					if ok {
						u := url.URL{Scheme: "ss", User: url.UserPassword(method, password), Host: decoded[at+1:], Fragment: fragment}
						s = u.String()
					}
				}
			}
		}
	}
	if strings.HasPrefix(s, "vmess://") {
		return vmessLink(s)
	}
	address, _, _ := strings.Cut(strings.TrimSpace(s), "#")
	u, e := url.Parse(address)
	bad := errors.New("Unsupported configuration")
	if e != nil {
		return n, errors.New("Malformed URL")
	}
	if u.Hostname() == "" {
		return n, errors.New("Missing server address")
	}
	if u.Path != "" && u.Path != "/" {
		return n, errors.New("Unsupported URL path")
	}
	if u.Scheme == "ss" {
		return ssLink(u)
	}
	n.Type = u.Scheme
	n.Host = strings.ToLower(u.Hostname())
	portText := u.Port()
	if portText == "" && (n.Type == "hy2" || n.Type == "hysteria2") {
		portText = "443"
	}
	port, e := strconv.ParseUint(portText, 10, 16)
	if e != nil || port == 0 {
		return n, errors.New("Invalid server port")
	}
	n.Port = uint16(port)
	if u.User != nil {
		n.User = u.User.Username()
		n.Password, _ = u.User.Password()
	}
	q, e := parseLinkQuery(u.RawQuery, n.Type)
	if e != nil {
		return n, e
	}
	switch n.Type {
	case "hy2", "hysteria2":
		return hysteriaLink(u, n, q)
	case "https":
		n.Type = "http"
		n.TLS = true
	case "socks5":
		n.Type = "socks"
	case "http", "socks":
	case "trojan", "vless":
		if n.User == "" || n.Password != "" {
			return n, errors.New("Invalid proxy credentials format")
		}
		n.TLS = n.Type == "trojan"
		keys := make([]string, 0, len(q))
		for k := range q {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := q[k]
			if len(v) != 1 {
				return n, errors.New("Duplicate query parameter")
			}
			switch k {
			case "security":
				switch v[0] {
				case "":
					continue
				case "reality":
					n.TLS = true
					n.Reality = true
				case "tls":
					n.TLS = true
				case "none":
					n.TLS = false
				default:
					return n, errors.New("Unsupported security mode")
				}
			case "fp":
				n.Fingerprint = v[0]
			case "pbk":
				n.PublicKey = v[0]
			case "sid":
				n.ShortID = v[0]
			case "sni":
				n.SNI = v[0]
			case "type":
				n.Transport = v[0]
			case "path":
				n.Path = v[0]
			case "host":
				n.Header = v[0]
			case "serviceName":
				n.Service = v[0]
			case "flow":
				n.Flow = v[0]
			case "Telegram":
				continue
			case "mode":
				if q.Get("type") == "xhttp" {
					n.Mode = v[0]
				} else if v[0] != "" && !(q.Get("type") == "grpc" && v[0] == "gun") {
					return n, errors.New("Unsupported transport mode")
				}
			case "ed":
				if q.Get("type") != "ws" {
					return n, bad
				}
				if v[0] != "" {
					value, err := strconv.ParseUint(v[0], 10, 32)
					if err != nil || value > 65535 {
						return n, bad
					}
					n.EarlyData = uint32(value)
				}
			case "eh":
				if q.Get("type") != "ws" || strings.ContainsAny(v[0], "\r\n: ") {
					return n, bad
				}
				n.EarlyDataHeader = v[0]
			case "spx":
				n.SpiderX = v[0]
			case "alpn":
				n.ALPN = v[0]
			case "allowInsecure", "insecure", "allowinsecure":
				if other := q.Get("allowInsecure"); k != "allowInsecure" && other != "" && other != v[0] {
					return n, errors.New("Conflicting TLS options")
				}
				switch v[0] {
				case "0", "false", "":
				case "1", "true":
					n.Insecure = true
				default:
					return n, bad
				}
			case "fm":
				var mask struct {
					TCP []struct {
						Type     string
						Settings struct{ Packets, Length, Delay string }
					}
				}
				decoder := json.NewDecoder(strings.NewReader(v[0]))
				decoder.DisallowUnknownFields()
				if !json.Valid([]byte(v[0])) || decoder.Decode(&mask) != nil || len(mask.TCP) == 0 || q.Get("type") != "xhttp" {
					return n, bad
				}
				for _, entry := range mask.TCP {
					if entry.Type != "fragment" {
						return n, bad
					}
				}
				n.Mask = v[0]
			case "extra":
				if q.Get("type") != "xhttp" {
					return n, bad
				}
				var extra map[string]json.RawMessage
				if json.Unmarshal([]byte(v[0]), &extra) != nil || extra == nil {
					return n, bad
				}
				for key := range extra {
					if key != "xmux" && key != "xPaddingBytes" && key != "mode" {
						return n, bad
					}
				}
				if mode, ok := extra["mode"]; ok {
					var value string
					if json.Unmarshal(mode, &value) != nil || !validXHTTPMode(value) {
						return n, errors.New("Unsupported XHTTP mode")
					}
				}
				raw, _ := json.Marshal(extra)
				n.Extra = string(raw)
			case "packetEncoding", "packet_encoding":
				if n.Type != "vless" || (v[0] != "" && v[0] != "xudp" && v[0] != "packetaddr") {
					return n, errors.New("Unsupported packet encoding")
				}
				if len(q["packetEncoding"]) > 0 && len(q["packet_encoding"]) > 0 {
					return n, errors.New("Duplicate query parameter")
				}
				n.PacketEncoding = v[0]
			case "pcs":
				pin := strings.ReplaceAll(v[0], ":", "")
				raw, err := hex.DecodeString(pin)
				if err != nil || len(raw) != 32 {
					return n, errors.New("Invalid certificate SHA-256 pin")
				}
				n.CertPin = strings.ToLower(pin)
			case "authority":
				if q.Get("type") != "grpc" {
					return n, errors.New("Unsupported gRPC authority")
				}
				n.Authority = v[0]
			case "headerType":
				if n.Type == "vless" && v[0] == "http" && (q.Get("type") == "" || q.Get("type") == "raw" || q.Get("type") == "tcp") {
					n.TCPHeader = "http"
					break
				}
				if v[0] != "none" && v[0] != "" {
					return n, errors.New("Unsupported TCP header type")
				}
			case "encryption":
				if n.Type == "vless" && strings.HasPrefix(v[0], "mlkem768x25519plus.") {
					n.Encryption = v[0]
					break
				}
				if n.Type != "vless" || (v[0] != "none" && v[0] != "") {
					return n, errors.New("Unsupported encryption option")
				}
			default:
				return n, errors.New("Unsupported query parameter")
			}
		}
		if n.Transport == "xhttp" && n.Type != "vless" {
			return n, errors.New("XHTTP requires VLESS in Tunoryx")
		}
		switch n.Transport {
		case "tcp", "raw", "":
			n.Transport = ""
			if n.TCPHeader == "" {
				n.Header = ""
				n.Path = ""
			}
		case "ws", "grpc", "httpupgrade", "xhttp":
		default:
			return n, errors.New("Unsupported transport")
		}
		if n.Flow != "" && n.Type != "vless" || n.Service != "" && n.Transport != "grpc" || (n.Path != "" || n.Header != "") && n.TCPHeader == "" && n.Transport != "ws" && n.Transport != "httpupgrade" && n.Transport != "xhttp" || n.SNI != "" && !n.TLS {
			return n, bad
		}
	default:
		return n, errors.New("Unsupported protocol")
	}
	if (n.Type == "http" || n.Type == "socks") && len(q) > 0 {
		return n, bad
	}
	if n.Reality && n.PublicKey == "" || !n.Reality && (n.PublicKey != "" || n.ShortID != "") || !n.TLS && n.Fingerprint != "" {
		return n, errors.New("Invalid TLS or REALITY options")
	}
	if n.Reality && n.Fingerprint == "" {
		n.Fingerprint = "chrome"
	}
	if n.TLS && n.SNI == "" {
		n.SNI = n.Host
	}
	if n.CertPin != "" && (!n.TLS || n.Reality) {
		return n, errors.New("Certificate pin requires TLS")
	}
	if n.Engine() == EngineXray && (n.EarlyData != 0 || n.EarlyDataHeader != "") {
		return n, errors.New("Unsupported Xray websocket early data")
	}
	if n.Engine() == EngineXray && n.PacketEncoding == "packetaddr" {
		return n, errors.New("Unsupported Xray packet encoding")
	}
	if n.Transport == "xhttp" && !validXHTTPMode(n.Mode) {
		return n, errors.New("Unsupported XHTTP mode")
	}
	return n, nil
}

func validXHTTPMode(mode string) bool {
	switch mode {
	case "", "auto", "packet-up", "stream-up", "stream-one":
		return true
	}
	return false
}

func parseLinkQuery(raw, protocol string) (url.Values, error) {
	parts := strings.Split(raw, "&")
	transport := ""
	transportCount := 0
	for _, part := range parts {
		key, val, _ := strings.Cut(part, "=")
		decoded, err := url.QueryUnescape(key)
		if err == nil && decoded == "type" {
			transportCount++
			transport, _ = url.QueryUnescape(val)
		}
	}
	for i, part := range parts {
		if part == "extra=%" {
			parts[i] = ""
			continue
		}
		key, val, _ := strings.Cut(part, "=")
		decoded, err := url.QueryUnescape(key)
		if err == nil && decoded == "host" && protocol == "vless" && transportCount == 1 && (transport == "tcp" || transport == "raw") {
			if _, err := url.QueryUnescape(val); err != nil {
				parts[i] = "host="
			}
		}
	}
	q, err := url.ParseQuery(strings.Join(parts, "&"))
	if err != nil {
		return nil, errors.New("Malformed query encoding")
	}
	if values, ok := q["allowinsecure"]; ok {
		if other, exists := q["allowInsecure"]; exists && (len(other) != 1 || len(values) != 1 || other[0] != values[0]) {
			return nil, errors.New("Conflicting TLS options")
		}
		q["allowInsecure"] = values
		delete(q, "allowinsecure")
	}
	return q, nil
}

func FlagCountry(label string) string {
	var previous rune
	for _, current := range label {
		if previous >= '🇦' && previous <= '🇿' && current >= '🇦' && current <= '🇿' {
			return string([]rune{'A' + previous - '🇦', 'A' + current - '🇦'})
		}
		previous = current
	}
	return ""
}
