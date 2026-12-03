package gateway

import (
	"context"
	"path/filepath"
	"testing"

	"tunoryx/internal/feed"
	"tunoryx/internal/storage"
)

func TestImportValidationContinuesAfterInvalidItem(t *testing.T) {
	_, report, err := importCandidates(`{"outbounds":[
		{"type":"http","server":"host","server_port":80,"tls":null},
		{"type":"vless","server":"host","server_port":443},
		{"type":"http","server":"host","server_port":80}]}`)
	if err != nil || report.Received != 3 || report.Unique != 1 || len(report.Issues) != 2 || report.Issues[1].Reason != "Missing or invalid uuid" || report.Issues[0].Category != "invalid" {
		t.Fatal(report, err)
	}
	_, report, err = importCandidates("proxies:\n  - bad\n  - {type: vless, server: host, port: 443, uuid: id, plugin: example}\n  - {type: http, server: host, port: 80}")
	if err != nil || report.Unique != 1 || len(report.Issues) != 2 || report.Issues[1].Protocol != "vless" || report.Issues[1].Category != "unsupported" {
		t.Fatal(report, err)
	}
}

func TestImportRealityFormatsPreserveStoredID(t *testing.T) {
	const native = `{"type":"vless","uuid":"id","server":"host","server_port":443,"tls":{"enabled":true,"reality":{"enabled":true,"public_key":"key"}}}`
	node, err := feed.Native([]byte(native))
	if err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(filepath.Join(t.TempDir(), "nodes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := New(ctx, db, "https://example.org", 1)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := p.ImportDetailed(`{"outbounds":[`+native+`]}`, nil, 0, nil); err != nil || r.Added != 1 {
		t.Fatal(r, err)
	}
	q, err := New(ctx, db, "https://example.org", 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"vless://id@host:443?security=reality&pbk=key", "proxies:\n  - {type: vless, server: host, port: 443, uuid: id, reality-opts: {public-key: key}}"} {
		ids := map[string]bool{}
		r, err := q.ImportDetailed(text, ids, 0, nil)
		if err != nil || r.AlreadyKnown != 1 || !ids[node.Key()] || r.Added != 0 {
			t.Fatal(r, ids, err)
		}
	}
}

func TestRejectUnsupportedXrayOptionsAtImport(t *testing.T) {
	_, r, err := importCandidates("vless://id@host:443?security=reality&pbk=key&spx=/&type=grpc&packetEncoding=packetaddr\nvless://id@host:443?type=xhttp&mode=unknown\nvless://id@host:443?type=xhttp&mode=stream-up")
	if err != nil || r.Selected != 0 || r.Unique != 1 || len(r.Issues) != 2 || r.Issues[0].Category != "unsupported" || r.Issues[1].Category != "unsupported" {
		t.Fatal(r, err)
	}
}
