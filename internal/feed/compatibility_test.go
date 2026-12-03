package feed

import (
	"encoding/base64"
	"testing"
)

func TestImportCompatibility(t *testing.T) {
	const base = "vless://id@example.org:443?type=tcp&security=reality&pbk=test"
	original, err := Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"&host=/%3", "&headerType=", "&headerType=none"} {
		got, err := Parse(base + suffix)
		if err != nil || got.Key() != original.Key() {
			t.Fatal(suffix, err)
		}
	}
	got, err := Parse(base + "&packetEncoding=xudp")
	if err != nil || got.PacketEncoding != "xudp" {
		t.Fatal(err)
	}
	got, err = Parse("vless://id@example.org:443?type=grpc&security=tls&authority=&serviceName=test")
	if err != nil || got.Service != "test" {
		t.Fatal(err)
	}
	const vm = `{"add":"example.org","port":443,"id":"id","net":"tcp","ech":"","pqv":""}`
	if _, err := Parse("vmess://" + base64.RawStdEncoding.EncodeToString([]byte(vm))); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{base + "&packetEncoding=unknown", base + "&sni=%3", base + "&headerType=invalid", base + "&host=%3&host=abc", "vless://id@example.org:443?type=ws&host=%3", "vless://id@example.org:443?type=ws&authority=example.org"} {
		if _, err := Parse(link); err == nil {
			t.Fatal("invalid link accepted")
		}
	}
	if _, err := Parse("vmess://" + base64.RawStdEncoding.EncodeToString([]byte(`{"add":"example.org","port":443,"id":"id","ech":"enabled"}`))); err == nil {
		t.Fatal("unsupported ECH accepted")
	}
}
