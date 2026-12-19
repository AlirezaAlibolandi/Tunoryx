package feed

import (
	"encoding/base64"
	"testing"
)

func TestLegacyShadowsocksDeduplicates(t *testing.T) {
	legacy := "ss://" + base64.RawStdEncoding.EncodeToString([]byte("aes-128-gcm:secret@server.example:443"))
	a, err := Parse(legacy)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Parse("ss://aes-128-gcm:secret@server.example:443")
	if err != nil || a.ImportKey() != b.ImportKey() {
		t.Fatal("legacy shadowsocks not normalized", err)
	}
}

func TestWebsocketEarlyDataPreserved(t *testing.T) {
	n, err := Parse("vless://00000000-0000-4000-8000-000000000001@server.example:443?type=ws&security=tls&ed=2048&eh=Sec-WebSocket-Protocol&allowinsecure=0")
	if err != nil || n.EarlyData != 2048 || n.EarlyDataHeader != "Sec-WebSocket-Protocol" {
		t.Fatal("early data lost", err)
	}
	if _, err = n.OutboundOptions(n.Host); err != nil {
		t.Fatal(err)
	}
	if _, ok := ShareLink(n); !ok {
		t.Fatal("websocket early data missing from export")
	}
}
