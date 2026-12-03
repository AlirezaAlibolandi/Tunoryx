package feed

import "testing"

func TestLinks(t *testing.T) {
	for _, link := range []string{"https://host:443", "vless://id@host:443?type=ws&security=tls&path=%2Fx", "ss://YWVzLTEyOC1nY206cHc@host:1234"} {
		if _, e := Parse(link); e != nil {
			t.Fatal(link, e)
		}
	}
	for _, s := range []string{"trojan://pw@host:443?allowInsecure=invalid", "http://host:12?plugin=1", "vless://id@host:12?type=unknown"} {
		if _, e := Parse(s); e == nil {
			t.Fatal(s)
		}
	}
}

func TestVLESSRealityTCPHeaderNone(t *testing.T) {
	const base = "vless://00000000-0000-4000-8000-000000000001@example.org:111?encryption=none&security=reality&type=tcp&flow=xtls-rprx-vision&sni=example.net&fp=firefox&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&sid=0102030405060708"
	expected, err := Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	node, err := Parse(base + "&headerType=none#%F0%9F%87%A9%F0%9F%87%AA%20Germany")
	if err != nil || node != expected || !node.Reality || node.Transport != "" || node.Fingerprint != "firefox" {
		t.Fatal(node, err)
	}
	for _, suffix := range []string{"&headerType=invalid", "&headerType=none&headerType=none"} {
		if _, err := Parse(base + suffix); err == nil {
			t.Fatalf("unexpectedly accepted %s", suffix)
		}
	}
}

func TestExtendedSubscriptionTransports(t *testing.T) {
	links := []string{
		"vless://id@example.org:443?type=xhttp&security=tls&mode=stream-one&alpn=h2&extra=%7B%22xmux%22%3A%7B%7D%7D",
		"vless://id@example.org:443?type=raw&security=reality&pbk=test&spx=%2F&fp=firefox&insecure=0#label%",
		"vless://id@example.org:443?type=grpc&security=tls&mode=gun&serviceName=test",
		"ss://YWVzLTEyOC1nY206cHc@example.org:4567?type=tcp&headerType=none",
	}
	for _, link := range links {
		if _, err := Parse(link); err != nil {
			t.Errorf("unexpected parse failure: %v", err)
		}
	}
}

func TestSubscriptionEngineCompatibility(t *testing.T) {
	for _, test := range []struct{ link, engine string }{
		{"hysteria2://pass@host:443?sni=example.org", "sing-box"},
		{"hy2://pass@host?obfs=salamander&obfs-password=test", "sing-box"},
		{"trojan://pass@host:443?allowInsecure=0&insecure=0&headerType=none", "sing-box"},
		{"vless://id@host:443?type=tcp&security=tls&headerType=http&host=front.example", "xray"},
		{"vless://id@host:443?type=grpc&security=reality&pbk=key&spx=/", "xray"},
	} {
		n, err := Parse(test.link)
		if err != nil || n.Engine() != test.engine {
			t.Fatal(test.engine, err)
		}
	}
}
