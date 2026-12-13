// Command catalog serves a read-only menu as HTML and JSON.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"shanraq.com"
	"shanraq.com/assets"
	"shanraq.com/examples/catalog/menu"
	"shanraq.com/security"
)

func english(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Language", "en")
		next.ServeHTTP(w, r)
	})
}

func routes() http.Handler {
	mux := http.NewServeMux()
	menu.Register(mux, "/{$}")
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", security.Static(assets.Public)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	return security.Protect(english(mux))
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
