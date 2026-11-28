package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"tunoryx/internal/gateway"
	"tunoryx/internal/storage"
)

func TestDashboardSubscription(t *testing.T) {
	dir := t.TempDir()
	db, e := storage.Open(filepath.Join(dir, "db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	p, e := gateway.New(context.Background(), db, "https://example.org", 1)
	if e != nil {
		t.Fatal(e)
	}
	remote := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("http://example.org:1234\nunknown")) }))
	defer remote.Close()
	link := remote.URL + "/secret"
	m, e := newSources(dir, nil, p)
	if e != nil {
		t.Fatal(e)
	}
	m.client = remote.Client()
	mux := http.NewServeMux()
	m.routes(mux)
	for _, want := range []int{202, 409} {
		b, _ := json.Marshal(map[string]string{"url": link})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/sources", strings.NewReader(string(b))))
		if w.Code != want {
			t.Fatal(w.Code)
		}
	}
	m.fetch(context.Background(), m.items[0])
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/sources", nil))
	var rows []struct {
		State              string
		Added, Unsupported int
		Progress           gateway.Progress
	}
	if e = json.Unmarshal(w.Body.Bytes(), &rows); e != nil || len(rows) != 1 || rows[0].State != "ready" || rows[0].Added != 1 || rows[0].Unsupported != 1 || rows[0].Progress.Pending != 1 || strings.Contains(w.Body.String(), "/secret") {
		t.Fatal(w.Body.String(), e)
	}
	restored, e := newSources(dir, nil, p)
	if e != nil || len(restored.items) != 1 || restored.items[0].link != link || len(restored.items[0].ids) != 1 {
		t.Fatal("subscription lost", e)
	}
}
