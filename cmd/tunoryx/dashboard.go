package main

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed web/* web/vazirmatn.woff2 web/vazirmatn-OFL.txt
var dashboardAssets embed.FS

func dashboardRoutes(mux *http.ServeMux) {
	root, _ := fs.Sub(dashboardAssets, "web")
	for _, name := range []string{"control.js", "client-route.js", "client.css", "style.css", "app.js", "custom.js", "clients.js", "help.js", "i18n.js", "i18n-fa.js", "login.js", "logo.png", "brand-banner.png", "vazirmatn.woff2", "vazirmatn-OFL.txt"} {
		path := name
		mux.HandleFunc("GET /assets/"+path, func(w http.ResponseWriter, r *http.Request) {
			if path == "vazirmatn.woff2" {
				w.Header().Set("Content-Type", "font/woff2")
			}
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, root, path)
		})
	}
	mux.HandleFunc("GET /admin", func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, root, "index.html") })
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, root, "login.html") })
}
