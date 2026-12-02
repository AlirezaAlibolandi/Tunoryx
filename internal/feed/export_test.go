package feed

import (
	"encoding/base64"
	"testing"
)

func TestShareLinkRoundTrip(t *testing.T) {
	links := []string{
		"vless://id@example.org:443?security=reality&pbk=key&sid=abc&flow=xtls-rprx-vision&packetEncoding=xudp&type=tcp",
		"vless://id@example.org:443?security=tls&type=xhttp&path=%2Fa&host=example.org&mode=auto&spx=%2Fpath&extra=%7B%22xPaddingBytes%22%3A%22100-200%22%7D",
		"vless://id@example.org:443?security=tls&type=grpc&serviceName=a%2Fb",
		"vless://id@example.org:443?security=tls&type=ws&path=%2Fweb&host=cdn.example.org&alpn=h2%2Chttp%2F1.1&allowInsecure=1",
		"trojan://pw%3A%40%23@example.org:443?security=tls&sni=example.org",
		"https://user:p%40ss@example.org:443",
		"socks5://user:pass@[2001:db8::1]:1080",
		"ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:password:with:colon")) + "@example.org:443",
		"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"sample","add":"example.org","port":"443","id":"id","aid":"0","scy":"auto","net":"ws","host":"cdn.example.org","path":"/a","tls":"tls","fp":"chrome","alpn":"h2"}`)),
	}
	for i, link := range links {
		n, err := Parse(link)
		if err != nil {
			t.Fatalf("parse input %d: %v", i, err)
		}
		exported, ok := ShareLink(n)
		if !ok {
			t.Fatalf("missing link %d (%s)", i, n.Type)
		}
		got, err := Parse(exported)
		if err != nil || got.Key() != n.Key() {
			t.Fatalf("round trip failed %d", i)
		}
	}
}

func TestNativeExportRoundTrip(t *testing.T) {
	for _, raw := range []string{`{"type":"hysteria2","server":"example.org","server_port":443,"password":"test","tls":{"enabled":true,"server_name":"example.org"}}`, `{"type":"tuic","server":"example.org","server_port":443,"uuid":"id","password":"test","congestion_control":"bbr","tls":{"enabled":true}}`, `{"type":"vmess","server":"example.org","server_port":443,"uuid":"id","global_padding":true}`, `{"type":"socks","server":"example.org","server_port":1080,"version":"5","username":"test","password":"test"}`} {
		n, err := Native([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := ShareLink(n); ok {
			t.Fatal("lossy native conversion accepted")
		}
		b, ok := NativeExport(n)
		if !ok {
			t.Fatal("native export missing", n.Type)
		}
		got, err := Native(b)
		if err != nil || got.Key() != n.Key() {
			t.Fatal("native round trip failed", n.Type)
		}
	}
}
