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
