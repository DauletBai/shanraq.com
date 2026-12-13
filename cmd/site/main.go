// Command site serves Shanraq's documentation and live examples.
package main

import (
	"context"
	"embed"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"shanraq.com"
	"shanraq.com/assets"
	"shanraq.com/examples/catalog/menu"
	"shanraq.com/observe"
)

//go:embed templates/*.html static/*
var site embed.FS

type sample struct{ Label, URL, Code string }

var samples = []sample{
	{"Routing", "/hello/Go", `mux := http.NewServeMux()

mux.HandleFunc("GET /hello/{name}", func(w http.ResponseWriter, r *http.Request) {
    name := r.PathValue("name")
    fmt.Fprintf(w, "Hello, %s!", name)
})`},
	{"JSON API", "/api/menu", `type Menu struct {
    Currency string ` + "\x60json:\"currency\"\x60" + `
    Items    []Item ` + "\x60json:\"items\"\x60" + `
}

mux.Handle("GET /api/menu", shanraq.JSON(http.StatusOK, loadMenu))`},
	{"Templates", "/examples/catalog", `page := template.Must(template.New("menu").
    Funcs(template.FuncMap{"price": kz.Tenge}).
    Parse(source))

mux.Handle("GET /examples/catalog", shanraq.HTML(page, "menu", load))`},
}

type pageData struct {
	Section, Title string
	Samples        []sample
}

func routes() http.Handler {
	toggle := template.Must(template.ParseFS(assets.Files, "toggle.html"))
	toggle.Funcs(template.FuncMap{"highlightGo": highlightGo})
	pages := template.Must(toggle.ParseFS(site, "templates/*.html"))
	monitor := observe.New(observe.Options{AccessLog: true, Logger: slog.New(slog.NewJSONHandler(os.Stdout, nil))})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", observe.Health)
	mux.HandleFunc("GET /readyz", observe.Ready(time.Second))
	for _, p := range []struct{ url, section, title string }{
		{"/{$}", "home", "Shanraq.com — Web Framework"},
		{"/docs", "docs", "Documentation · Shanraq"},
		{"/examples", "examples", "Examples · Shanraq"},
		{"/cli", "cli", "CLI reference · Shanraq"},
	} {
		mux.Handle("GET "+p.url, shanraq.HTML(pages, "layout", func(*http.Request) (pageData, error) {
			return pageData{p.section, p.title, samples}, nil
		}))
	}
	mux.Handle("GET /static/", http.FileServerFS(site))
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServerFS(assets.Files)))
	mux.HandleFunc("GET /hello/{name}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "Hello, %s!", r.PathValue("name"))
	})
	menu.Register(mux, "/examples/catalog")
	return monitor.HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Language", "en")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	}))
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	slog.Info("Shanraq.com — Web Framework", "addr", addr)
	if err := shanraq.ListenAndServe(ctx, addr, routes()); err != nil {
		slog.Error("server", "error", err)
		os.Exit(1)
	}
}
