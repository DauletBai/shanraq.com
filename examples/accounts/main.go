// Command accounts runs a loopback-only browser session example.
package main

import (
	"context"
	"embed"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"shanraq.com"
	"shanraq.com/assets"
	"shanraq.com/auth"
)

//go:embed index.html app.js
var files embed.FS

func routes() http.Handler {
	sessions, err := auth.NewSessions(auth.NewMemoryStore(), auth.SessionOptions{
		AllowRegistration: true,
		DefaultRoles:      []string{"member"},
		Roles: map[string][]string{
			"member": {"reports:read"},
			"admin":  {"reports:read", "reports:publish"},
		},
	})
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	sessions.Register(mux)
	allowed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.Handle("GET /reports", sessions.Require("reports:read")(allowed))
	mux.Handle("GET /admin", sessions.RequireRole("admin")(allowed))
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServerFS(assets.Files)))
	mux.Handle("GET /app.js", http.FileServerFS(files))
	t := template.Must(template.ParseFS(assets.Files, "toggle.html"))
	template.Must(t.ParseFS(files, "index.html"))
	mux.Handle("GET /{$}", shanraq.HTML(t, "index.html", func(*http.Request) (struct{}, error) { return struct{}{}, nil }))
	return mux
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.Info("Shanraq session example", "url", "http://localhost:8082")
	if err := shanraq.ListenAndServe(ctx, "127.0.0.1:8082", routes()); err != nil {
		slog.Error("server", "error", err)
		os.Exit(1)
	}
}
