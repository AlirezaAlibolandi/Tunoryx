package gateway

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"tunoryx/internal/storage"
)

func TestImportReportCounts(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := New(context.Background(), db, "https://example.org", 1)
	if err != nil {
		t.Fatal(err)
	}
	text := "# comment\nhttp://example.org:443#one\nhttp://example.org:443#two\nsocks5://example.org:1080\nvless://SECRET@example.org:443?type=unsupported\n"
	for i := 0; i < 2; i++ {
		ids := map[string]bool{}
		report, err := p.ImportDetailed(text, ids, 1, []string{"http"})
		if err != nil || report.Received != 4 || report.Parsed != 3 || report.Unique != 2 || report.Duplicates != 1 || report.Unsupported != 1 || report.Filtered != 1 || report.Selected != 1 || report.Added != 1-i || report.AlreadyKnown != i || len(ids) != 1 || len(report.Issues) != 1 || report.Issues[0].Position != 5 || report.Issues[0].Reason != "Unsupported transport" {
			t.Fatalf("bad report %+v: %v", report, err)
		}
		b, _ := json.Marshal(report)
		if strings.Contains(string(b), "SECRET") || strings.Contains(string(b), "example.org") {
			t.Fatal("credentials leaked")
		}
	}
	if p.Stats().Nodes != 1 {
		t.Fatal("duplicate inserted")
	}
}

func TestImportReportJSON(t *testing.T) {
	_, r, e := importCandidates(`{"outbounds":[{"type":"http","server":"example.org","server_port":443},{"type":"unsupported","password":"private"}]}`)
	if e != nil || r.Received != 2 || r.Parsed != 1 || r.Unsupported != 1 || len(r.Issues) != 1 || r.Issues[0].Position != 2 {
		t.Fatal(r, e)
	}
}
