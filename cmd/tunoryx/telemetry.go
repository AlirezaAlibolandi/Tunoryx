package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"tunoryx/internal/gateway"
)

func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
func pagination(r *http.Request) (int, int) {
	q := r.URL.Query()
	o, _ := strconv.Atoi(q.Get("offset"))
	l, _ := strconv.Atoi(q.Get("limit"))
	if l <= 0 {
		l = 50
	}
	return max(0, o), min(100, l)
}
func proxyPage(w http.ResponseWriter, r *http.Request, p *gateway.Pool, ids []string) {
	o, l := pagination(r)
	q := r.URL.Query()
	rows, total := p.ProxyPage(ids, q.Get("q"), q.Get("status"), q.Get("ip"), o, l)
	respond(w, map[string]any{"items": rows, "total": total, "offset": o, "limit": l})
}
func telemetryRoutes(mux *http.ServeMux, p *gateway.Pool, speed string) {
	mux.HandleFunc("GET /api/proxies", func(w http.ResponseWriter, r *http.Request) { proxyPage(w, r, p, nil) })
	mux.HandleFunc("GET /api/proxies/{id}", func(w http.ResponseWriter, r *http.Request) {
		v, ok := p.Proxy(r.PathValue("id"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		respond(w, v)
	})
	mux.HandleFunc("POST /api/proxies/{id}/test", func(w http.ResponseWriter, r *http.Request) {
		if !p.Retest(r.PathValue("id")) {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(202)
	})
	mux.HandleFunc("POST /api/proxies/{id}/speedtest", func(w http.ResponseWriter, r *http.Request) {
		if e := p.SpeedTest(r.Context(), r.PathValue("id"), speed); e != nil {
			http.Error(w, e.Error(), 409)
			return
		}
		v, _ := p.Proxy(r.PathValue("id"))
		respond(w, v)
	})
	mux.HandleFunc("GET /api/connections", func(w http.ResponseWriter, r *http.Request) { respond(w, p.Connections()) })
	mux.HandleFunc("DELETE /api/connections/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !p.Disconnect(r.PathValue("id")) {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/ips", func(w http.ResponseWriter, r *http.Request) {
		rows := p.IPs()
		o, l := pagination(r)
		start := min(o, len(rows))
		end := min(start+l, len(rows))
		respond(w, map[string]any{"items": rows[start:end], "total": len(rows), "offset": o, "limit": l})
	})
}
