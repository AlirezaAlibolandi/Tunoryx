package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"tunoryx/internal/logging"
	"tunoryx/internal/storage"
)

type auditResponse struct {
	http.ResponseWriter
	status int
}

func (w *auditResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *auditResponse) WriteHeader(s int) {
	if w.status != 0 {
		return
	}
	w.status = s
	w.ResponseWriter.WriteHeader(s)
}
func (w *auditResponse) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(b)
}
func auditRequest(next http.Handler, w http.ResponseWriter, r *http.Request) {
	a := &auditResponse{ResponseWriter: w}
	next.ServeHTTP(a, r)
	status := a.status
	if status == 0 {
		status = 200
	}
	pattern := r.Pattern
	if pattern == "" {
		pattern = "unmatched API"
	}
	logging.Emit(logging.Event{Kind: "audit", Category: "Admin", Message: pattern, Status: strconv.Itoa(status)})
}
func logKind(s string) bool { return s == "traffic" || s == "system" || s == "audit" }
func logFilter(r *http.Request, kind string, limit int) storage.LogFilter {
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	query := q.Get("q")
	if len(query) > 256 {
		query = query[:256]
	}
	from, _ := time.Parse(time.RFC3339, q.Get("from"))
	to, _ := time.Parse(time.RFC3339, q.Get("to"))
	var after, until int64
	if !from.IsZero() {
		after = from.UnixMilli()
	}
	if !to.IsZero() {
		until = to.UnixMilli()
	}
	return storage.LogFilter{Kind: kind, Query: query, Client: q.Get("client"), Status: q.Get("status"), Before: before, After: after, Until: until, Limit: limit}
}
func logRoutes(mux *http.ServeMux, m *logging.Manager) {
	mux.HandleFunc("GET /api/logs/status", func(w http.ResponseWriter, r *http.Request) {
		respond(w, map[string]any{"available": true, "revision": m.Revision(), "dropped": m.Dropped()})
	})
	mux.HandleFunc("GET /api/settings/logs", func(w http.ResponseWriter, r *http.Request) { respond(w, m.Settings()) })
	mux.HandleFunc("PATCH /api/settings/logs", func(w http.ResponseWriter, r *http.Request) {
		s := m.Settings()
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		d.DisallowUnknownFields()
		if d.Decode(&s) != nil || d.Decode(new(any)) != io.EOF || !s.Valid() {
			http.Error(w, "invalid log settings", 400)
			return
		}
		if m.Save(s) != nil {
			http.Error(w, "cannot save log settings", 500)
			return
		}
		respond(w, s)
	})
	mux.HandleFunc("GET /api/logs/{kind}", func(w http.ResponseWriter, r *http.Request) {
		kind := r.PathValue("kind")
		if !logKind(kind) {
			http.NotFound(w, r)
			return
		}
		rows, err := m.List(logFilter(r, kind, 51))
		if err != nil {
			http.Error(w, "log query failed", 500)
			return
		}
		var cursor int64
		if len(rows) > 50 {
			rows = rows[:50]
			cursor = rows[len(rows)-1].ID
		}
		respond(w, map[string]any{"items": rows, "next": cursor, "dropped": m.Dropped()})
	})
	mux.HandleFunc("DELETE /api/logs/{kind}", func(w http.ResponseWriter, r *http.Request) {
		kind := r.PathValue("kind")
		if kind != "traffic" && kind != "system" {
			http.NotFound(w, r)
			return
		}
		if m.Clear(kind) != nil {
			http.Error(w, "log clear failed", 500)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/logs/export", func(w http.ResponseWriter, r *http.Request) {
		kind := r.URL.Query().Get("kind")
		if !logKind(kind) {
			http.Error(w, "invalid log kind", 400)
			return
		}
		rows, err := m.List(logFilter(r, kind, 1000))
		if err != nil {
			http.Error(w, "log query failed", 500)
			return
		}
		if r.URL.Query().Get("format") != "csv" {
			w.Header().Set("Content-Disposition", "attachment; filename=logs.json")
			respond(w, rows)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=logs.csv")
		c := csv.NewWriter(w)
		defer c.Flush()
		c.Write([]string{"time", "kind", "level", "category", "status", "client", "destination", "route", "exit_ip", "uploaded", "downloaded", "message"})
		safe := func(v string) string {
			if strings.HasPrefix(v, "=") || strings.HasPrefix(v, "+") || strings.HasPrefix(v, "-") || strings.HasPrefix(v, "@") || strings.HasPrefix(v, "\t") || strings.HasPrefix(v, "\r") {
				return "'" + v
			}
			return v
		}
		for _, e := range rows {
			c.Write([]string{e.Time.Format(time.RFC3339), e.Kind, e.Level, e.Category, e.Status, safe(e.Client), safe(e.Destination), e.Route, e.ExitIP, strconv.FormatInt(e.Uploaded, 10), strconv.FormatInt(e.Downloaded, 10), safe(e.Message)})
		}
	})
	mux.HandleFunc("GET /api/logs/statistics", func(w http.ResponseWriter, r *http.Request) {
		rows, err := m.List(logFilter(r, "traffic", 1000))
		if err != nil {
			http.Error(w, "log query failed", 500)
			return
		}
		type destination struct {
			Name        string `json:"name"`
			Connections int    `json:"connections"`
			Bytes       int64  `json:"bytes"`
		}
		by := map[string]*destination{}
		failed := 0
		var total int64
		for _, e := range rows {
			if e.Status != "CLOSED" && e.Status != "COMPLETED" {
				failed++
			}
			total += e.Downloaded + e.Uploaded
			if e.Destination == "" {
				continue
			}
			d := by[e.Destination]
			if d == nil {
				d = &destination{Name: e.Destination}
				by[e.Destination] = d
			}
			d.Connections++
			d.Bytes += e.Downloaded + e.Uploaded
		}
		list := make([]destination, 0, len(by))
		for _, d := range by {
			list = append(list, *d)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Bytes > list[j].Bytes })
		unique := len(list)
		if len(list) > 20 {
			list = list[:20]
		}
		respond(w, map[string]any{"sample": len(rows), "failed": failed, "bytes": total, "unique": unique, "destinations": list})
	})
	mux.HandleFunc("GET /api/logs/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		ctl := http.NewResponseController(w)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			if check, ok := r.Context().Value(sessionCheckKey{}).(func() bool); ok && !check() {
				return
			}
			ctl.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err := fmt.Fprintf(w, "event: revision\ndata: %d\n\n", m.Revision()); err != nil {
				return
			}
			if ctl.Flush() != nil {
				return
			}
			select {
			case <-r.Context().Done():
				return
			case <-tick.C:
			}
		}
	})
}
