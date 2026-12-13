// Command site serves Shanraq's documentation and live examples.
package main

import (
	"context"
	"embed"
	"flag"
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
	"shanraq.com/config"
	"shanraq.com/examples/catalog/menu"
	"shanraq.com/observe"
	"shanraq.com/security"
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

func routes(ctx context.Context, mux *shanraq.Mux) http.Handler {
	toggle := template.Must(template.ParseFS(assets.Files, "toggle.html"))
	toggle.Funcs(template.FuncMap{"highlightGo": highlightGo})
	pages := template.Must(toggle.ParseFS(site, "templates/*.html"))
	mux.HandleFunc("GET /healthz", observe.Health)
	mux.HandleFunc("GET /readyz", observe.ReadyUntil(ctx, time.Second))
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
	mux.Handle("GET /static/", security.Static(site))
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", security.Static(assets.Public)))
	mux.HandleFunc("GET /hello/{name}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "Hello, %s!", r.PathValue("name"))
	})
	menu.Register(mux, "/examples/catalog")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Language", "en")
		mux.ServeHTTP(w, r)
	})
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	check := flag.Bool("check", false, "validate configuration and routes without listening")
	list := flag.Bool("routes", false, "print registered patterns without listening")
	flag.Parse()
	if flag.NArg() != 0 {
		slog.Error("unexpected arguments")
		os.Exit(2)
	}
	if err := run(*check, *list); err != nil {
		slog.Error("server", "error", err)
		os.Exit(1)
	}
}

func run(check, list bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.LoadHTTP()
	if err != nil {
		return err
	}
	mux := new(shanraq.Mux)
	handler := routes(ctx, mux)
	if list {
		for _, pattern := range mux.Patterns() {
			fmt.Println(pattern)
		}
		return nil
	}
	if check {
		slog.Info("configuration valid", "production", cfg.Production)
		return nil
	}
	return shanraq.Run(ctx, cfg, handler)
}
