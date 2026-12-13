// Command observe runs a loopback-only dashboard for a sample API.
package main

import (
	"context"
	"embed"
	"errors"
	"html/template"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"shanraq.com"
	"shanraq.com/assets"
	"shanraq.com/observe"
	"shanraq.com/security"
)

//go:embed app.css app.js
var public embed.FS

//go:embed index.html
var page string

func routes(out io.Writer) http.Handler {
	m := observe.New(observe.Options{Logger: slog.New(slog.NewJSONHandler(out, nil)), AccessLog: true})
	api := http.NewServeMux()
	api.HandleFunc("GET /api/fast", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	api.HandleFunc("GET /api/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(800 * time.Millisecond):
			w.WriteHeader(204)
		case <-r.Context().Done():
		}
	})
	api.HandleFunc("GET /api/panic", func(http.ResponseWriter, *http.Request) { panic("simulated failure") })

	// Only API calls contribute to the dashboard. Keep monitoring traffic separate.
	mux := http.NewServeMux()
	mux.Handle("/api/", m.HTTP(api))
	mux.HandleFunc("GET /metrics", m.Metrics)
	mux.HandleFunc("GET /healthz", observe.Health)
	var offline atomic.Bool
	mux.HandleFunc("GET /readyz", observe.Ready(time.Second, func(context.Context) error {
		if offline.Load() {
			return errors.New("simulated dependency offline")
		}
		return nil
	}))
	mux.HandleFunc("POST /dependency/{state}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Shanraq-Request") != "1" {
			http.Error(w, "Missing request header", 403)
			return
		}
		switch r.PathValue("state") {
		case "offline":
			offline.Store(true)
		case "online":
			offline.Store(false)
		default:
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(204)
	})
	mux.Handle("GET /snapshot", shanraq.JSON(200, func(*http.Request) (observe.Snapshot, error) { return m.Snapshot(), nil }))
	view := template.Must(template.New("page").ParseFS(assets.Files, "toggle.html"))
	template.Must(view.Parse(page))
	mux.Handle("GET /app.css", security.Static(public))
	mux.Handle("GET /app.js", security.Static(public))
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", security.Static(assets.Public)))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if err := view.Execute(w, nil); err != nil {
			log.Print(err)
		}
	})
	return security.Protect(mux)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Print("Observability demo at http://localhost:8085")
	if err := shanraq.ListenAndServe(ctx, "127.0.0.1:8085", routes(os.Stdout)); err != nil {
		log.Fatal(err)
	}
}
