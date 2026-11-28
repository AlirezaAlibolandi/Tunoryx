package feed

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

type Node struct {
 Country string `json:"country,omitempty"`
	Reality                                                     bool
	PublicKey, ShortID, Fingerprint                             string
	Options                                                     string
	Type, Host                                                  string
	Port                                                        uint16
	User, Password, SNI, Transport, Path, Header, Flow, Service string
	TLS                                                         bool
}

func (n Node) Key() string { n.Country = ""; b, _ := json.Marshal(n); return fmt.Sprintf("%x", sha256.Sum256(b)) }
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
	if strings.HasPrefix(s, "vmess://") {
		return vmessLink(s)
	}
	u, e := url.Parse(strings.TrimSpace(s))
	bad := errors.New("unsupported configuration")
	if e != nil || u.Hostname() == "" || u.Path != "" && u.Path != "/" {
		return n, bad
	}
	if u.Scheme == "ss" {
		return ssLink(u)
	}
	n.Type = u.Scheme
	n.Host = strings.ToLower(u.Hostname())
	port, e := strconv.ParseUint(u.Port(), 10, 16)
	if e != nil || port == 0 {
		return n, bad
	}
	n.Port = uint16(port)
	if u.User != nil {
		n.User = u.User.Username()
		n.Password, _ = u.User.Password()
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return n, bad
	}
	switch n.Type {
	case "https":
		n.Type = "http"
		n.TLS = true
	case "socks5":
		n.Type = "socks"
	case "http", "socks":
	case "trojan", "vless":
		if n.User == "" || n.Password != "" {
			return n, bad
		}
		n.TLS = n.Type == "trojan"
		for k, v := range q {
			if len(v) != 1 {
				return n, bad
			}
			switch k {
			case "security":
				switch v[0] {
				case "reality":
					n.TLS = true
					n.Reality = true
				case "tls":
					n.TLS = true
				case "none":
					n.TLS = false
				default:
					return n, bad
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
			case "headerType":
				if n.Type != "vless" || v[0] != "none" || (q.Get("type") != "" && q.Get("type") != "tcp") {
					return n, bad
				}
			case "encryption":
				if n.Type != "vless" || v[0] != "none" {
					return n, bad
				}
			default:
				return n, bad
			}
		}
		switch n.Transport {
		case "tcp":
			n.Transport = ""
		case "", "ws", "grpc", "httpupgrade":
		default:
			return n, bad
		}
		if n.Flow != "" && n.Type != "vless" || n.Service != "" && n.Transport != "grpc" || (n.Path != "" || n.Header != "") && n.Transport != "ws" && n.Transport != "httpupgrade" || n.SNI != "" && !n.TLS {
			return n, bad
		}
	default:
		return n, bad
	}
	if (n.Type == "http" || n.Type == "socks") && len(q) > 0 {
		return n, bad
	}
	if n.Reality && n.PublicKey == "" || !n.Reality && (n.PublicKey != "" || n.ShortID != "") || !n.TLS && n.Fingerprint != "" {
		return n, bad
	}
	if n.Reality && n.Fingerprint == "" {
		n.Fingerprint = "chrome"
	}
	if n.TLS && n.SNI == "" {
		n.SNI = n.Host
	}
	return n, nil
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
