package feed

import "testing"

func TestEngineSelection(t *testing.T) {
	for _, tc := range []struct {
		node Node
		want string
	}{
		{Node{Type: "vless", Transport: "xhttp"}, EngineXray},
		{Node{Type: "vless", Reality: true, SpiderX: "/"}, EngineXray},
		{Node{Type: "vless", Reality: true, Flow: "xtls-rprx-vision"}, "sing-box"},
		{Node{Type: "vless", TLS: true, SpiderX: "/"}, "sing-box"},
		{Node{Type: "trojan"}, "sing-box"},
	} {
		if got := tc.node.Engine(); got != tc.want {
			t.Errorf("engine for %+v = %q, want %q", tc.node, got, tc.want)
		}
	}
}
