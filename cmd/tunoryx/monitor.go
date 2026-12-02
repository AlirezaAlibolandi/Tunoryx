package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
	"tunoryx/internal/gateway"
)

type dashboardStatus struct {
	gateway.Stats
	TimeZone string
}

func statusWithTimezone(p *gateway.Pool, tz *timezoneSettings) dashboardStatus {
	return dashboardStatus{p.Stats(), tz.location().String()}
}
func monitoring(mux *http.ServeMux, p *gateway.Pool, tz *timezoneSettings) {
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		s := p.Stats()
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		fmt.Fprintf(w, "tunoryx_nodes %d\ntunoryx_healthy %d\ntunoryx_unique_ips %d\ntunoryx_connections %d\ntunoryx_checks_active %d\ntunoryx_probe_bytes_per_second %d\n", s.Nodes, s.Healthy, s.Unique, s.Active, s.Checking, s.SpeedBytesPerSecond)
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		f, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "stream unavailable", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		tick := time.NewTicker(3 * time.Second)
		defer tick.Stop()
		ctl := http.NewResponseController(w)
		for {
			if check, ok := r.Context().Value(sessionCheckKey{}).(func() bool); ok && !check() {
				return
			}
			ctl.SetWriteDeadline(time.Now().Add(5 * time.Second))
			b, _ := json.Marshal(statusWithTimezone(p, tz))
			if _, e := fmt.Fprintf(w, "event: status\ndata: %s\n\n", b); e != nil {
				return
			}
			f.Flush()
			select {
			case <-r.Context().Done():
				return
			case <-tick.C:
			}
		}
	})
}
