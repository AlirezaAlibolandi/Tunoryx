package feed

import "testing"

func TestLinks(t *testing.T) {
	for _, link := range []string{"https://host:443", "vless://id@host:443?type=ws&security=tls&path=%2Fx", "ss://YWVzLTEyOC1nY206cHc@host:1234"} {
		if _, e := Parse(link); e != nil {
			t.Fatal(link, e)
		}
	}
	for _, s := range []string{"trojan://pw@host:443?allowInsecure=1", "http://host:12?plugin=1", "vless://id@host:12?type=unknown"} {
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
	for _, suffix := range []string{"&headerType=http", "&headerType=none&headerType=none"} {
		if _, err := Parse(base + suffix); err == nil {
			t.Fatalf("unexpectedly accepted %s", suffix)
		}
	}
}
