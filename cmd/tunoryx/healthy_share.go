package main

import (
	"encoding/base64"
	"encoding/json"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"tunoryx/internal/feed"
)

type healthyShareValue struct {
	Enabled bool `json:"enabled"`
}

type healthyShare struct {
	mu    sync.RWMutex
	path  string
	value healthyShareValue
	nodes func() []feed.Node
}

type healthyShareExport struct {
	Healthy, LinkCount, NativeCount, Unavailable int
	Links                                        []string          `json:"-"`
	Outbounds                                    []json.RawMessage `json:"outbounds"`
}

func newHealthyShare(dir string, nodes func() []feed.Node) (*healthyShare, error) {
	s := &healthyShare{path: filepath.Join(dir, "healthy-share.json"), nodes: nodes}
	b, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &s.value); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *healthyShare) set(enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := healthyShareValue{Enabled: enabled}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err = writePrivate(s.path, b); err != nil {
		return err
	}
	s.value = v
	return nil
}

func (s *healthyShare) snapshot() healthyShareValue {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.value
}

func shareLocal(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate()
}

func (s *healthyShare) export() healthyShareExport {
	v := healthyShareExport{Outbounds: []json.RawMessage{}}
	for _, n := range s.nodes() {
		v.Healthy++
		link, ok := feed.ShareLink(n)
		native, nativeOK := feed.NativeExport(n)
		if ok {
			v.Links = append(v.Links, link)
		}
		if nativeOK {
			v.Outbounds = append(v.Outbounds, native)
		}
		if !ok && !nativeOK {
			v.Unavailable++
		}
	}
	v.LinkCount = len(v.Links)
	v.NativeCount = len(v.Outbounds)
	return v
}

func (s *healthyShare) status(w http.ResponseWriter) {
	v := s.snapshot()
	out := s.export()
	paths := map[string]string{}
	if v.Enabled {
		for _, f := range []string{"view", "base64", "text", "json"} {
			paths[f] = "/share/healthy/" + f
		}
	}
	respond(w, struct {
		Enabled     bool              `json:"enabled"`
		Healthy     int               `json:"healthy"`
		Links       int               `json:"links"`
		Native      int               `json:"native"`
		Unavailable int               `json:"unavailable"`
		Paths       map[string]string `json:"paths"`
	}{v.Enabled, out.Healthy, out.LinkCount, out.NativeCount, out.Unavailable, paths})
}

func (s *healthyShare) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/healthy-share", func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Cache-Control", "no-store"); s.status(w) })
	mux.HandleFunc("PUT /api/settings/healthy-share", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Enabled *bool `json:"enabled"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		d.DisallowUnknownFields()
		if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || req.Enabled == nil {
			http.Error(w, "Invalid sharing settings.", 400)
			return
		}
		if err := s.set(*req.Enabled); err != nil {
			http.Error(w, "Could not save sharing settings.", 500)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.status(w)
	})
	mux.HandleFunc("GET /share/healthy/{format}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store, private")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		v := s.snapshot()
		if !shareLocal(r) || !v.Enabled {
			http.NotFound(w, r)
			return
		}
		f := r.PathValue("format")
		if f != "base64" && f != "text" && f != "json" && f != "view" {
			http.NotFound(w, r)
			return
		}
		out := s.export()
		latest := s.snapshot()
		if !latest.Enabled {
			http.NotFound(w, r)
			return
		}
		if f == "view" {
			native, _ := json.MarshalIndent(struct {
				Outbounds []json.RawMessage `json:"outbounds"`
			}{out.Outbounds}, "", "  ")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_ = shareView.Execute(w, struct {
				Healthy, Links, Native, Unavailable int
				Text, JSON                          string
			}{out.Healthy, out.LinkCount, out.NativeCount, out.Unavailable, strings.Join(out.Links, "\n"), string(native)})
			return
		}

		if f == "json" {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_ = json.NewEncoder(w).Encode(struct {
				Outbounds []json.RawMessage `json:"outbounds"`
			}{out.Outbounds})
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		text := strings.Join(out.Links, "\n")
		if text != "" {
			text += "\n"
		}
		if f == "base64" {
			text = base64.StdEncoding.EncodeToString([]byte(text))
		}
		_, _ = io.WriteString(w, text)
	})
}

func isHealthySharePath(path string) bool {
	switch path {
	case "/share/healthy/view", "/share/healthy/base64", "/share/healthy/text", "/share/healthy/json":
		return true
	}
	return false
}

var shareView = template.Must(template.New("healthy-share").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex,nofollow"><title>Tunoryx · Healthy configurations</title><link rel="stylesheet" href="/assets/style.css"></head>
<body class="share-view"><main class="share-view-main"><header><h1>Tunoryx</h1><p class="muted">Healthy configurations · کانفیگ‌های سالم</p></header>
<section class="panel"><div class="metrics"><div class="tile"><span class="muted small">Verified · تأییدشده</span><b>{{.Healthy}}</b></div><div class="tile"><span class="muted small">Share links</span><b>{{.Links}}</b></div><div class="tile"><span class="muted small">Native JSON</span><b>{{.Native}}</b></div></div><p class="muted">Only recently verified, enabled configurations. Refresh to see the current list.</p><div class="actions share-view-actions"><a href="base64">Base64 subscription</a><a href="text">Plain text</a><a href="json">Native JSON</a></div>{{if .Unavailable}}<p class="error">{{.Unavailable}} configuration(s) cannot be exported without changing their settings.</p>{{end}}</section>
<section class="panel"><h2>Share links</h2>{{if .Links}}<pre class="share-view-code">{{.Text}}</pre>{{else}}<p class="muted">No exportable share links yet.</p>{{end}}</section><section class="panel"><h2>Native outbounds</h2>{{if .Native}}<pre class="share-view-code">{{.JSON}}</pre>{{else}}<p class="muted">No native outbounds.</p>{{end}}</section><p class="muted small">Anyone on the local network can access these upstream credentials while sharing is enabled.</p></main></body></html>`))
