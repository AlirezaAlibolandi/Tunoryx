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
	remote := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("http://example.org:1234#one\nhttp://example.org:1234#two\nunknown"))
	}))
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
		Duplicates         int
		Import             *gateway.ImportReport
		Progress           gateway.Progress
	}
	if e = json.Unmarshal(w.Body.Bytes(), &rows); e != nil || len(rows) != 1 || rows[0].State != "ready" || rows[0].Added != 1 || rows[0].Unsupported != 1 || rows[0].Duplicates != 1 || rows[0].Import == nil || rows[0].Import.Received != 3 || rows[0].Import.Unique != 1 || len(rows[0].Import.Issues) != 0 || rows[0].Progress.Pending != 1 || strings.Contains(w.Body.String(), "/secret") {
		t.Fatal(w.Body.String(), e)
	}
	m.fetch(context.Background(), m.items[0])
	if m.items[0].Import.Added != 0 || m.items[0].Import.AlreadyKnown != 1 || m.items[0].Duplicates != 1 {
		t.Fatal("refresh stats incorrect")
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/sources/"+m.items[0].ID, nil))
	if !strings.Contains(w.Body.String(), `"position":3`) {
		t.Fatal("rejection details missing")
	}
	if strings.Contains(w.Body.String(), "/secret") {
		t.Fatal("private URL leaked in details")
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/sources/"+m.items[0].ID+"/edit", nil))
	var editable struct{ URL string }
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &editable) != nil || editable.URL != link {
		t.Fatal("edit URL missing or cacheable")
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/sources/missing/edit", nil))
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
	protected := newAuth("secret-token").wrap(mux, "127.0.0.1:9090")
	request := httptest.NewRequest("GET", "http://127.0.0.1:9090/api/sources/"+m.items[0].ID+"/edit", nil)
	w = httptest.NewRecorder()
	protected.ServeHTTP(w, request)
	if w.Code != 401 || strings.Contains(w.Body.String(), "/secret") {
		t.Fatal("unauthenticated URL exposure")
	}
	testAuth(request, "secret-token")
	w = httptest.NewRecorder()
	protected.ServeHTTP(w, request)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "/secret") {
		t.Fatal("admin cannot read edit URL")
	}
	restored, e := newSources(dir, nil, p)
	if e != nil || len(restored.items) != 1 || restored.items[0].link != link || len(restored.items[0].ids) != 1 || restored.items[0].Import == nil || len(restored.items[0].Import.Issues) != 1 {
		t.Fatal("subscription lost", e)
	}
}
