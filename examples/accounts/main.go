// Command accounts runs a loopback-only browser session example.
package main

import (
	"context"
	"crypto/rand"
	"embed"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"shanraq.com"
	"shanraq.com/assets"
	"shanraq.com/auth"
	"shanraq.com/security"
	"shanraq.com/storage"
)

//go:embed index.html app.js files.js app.css
var files embed.FS

// The demo writes each simulated message to a private local file.
func routes(inbox string, disk *storage.Local) http.Handler {
	key := make([]byte, 32)
	rand.Read(key)
	sessions, err := auth.NewSessions(auth.NewMemoryStore(), auth.SessionOptions{
		AllowRegistration: true,
		SecurityKey:       key,
		SendMail: func(_ context.Context, m auth.Mail) error {
			f, err := os.CreateTemp(inbox, "message-*.txt")
			if err != nil {
				return err
			}
			if _, err = fmt.Fprintf(f, "To: %s\nSubject: %s\n\n%s\n", m.To, m.Subject, m.Code); err != nil {
				f.Close()
				return err
			}
			return f.Close()
		},
		DefaultRoles: []string{"member"},
		Roles: map[string][]string{
			"member": {"reports:read", "files:read", "files:write", "files:publish", "files:share"},
			"admin":  {"reports:read", "reports:publish"},
		},
	})
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	sessions.Register(mux)
	registerNotifications(mux, sessions, inbox)
	signingKey := make([]byte, 32)
	rand.Read(signingKey)
	uploads, err := storage.New(disk, storage.NewMemoryCatalog(), storage.Options{SigningKey: signingKey})
	if err != nil {
		panic(err)
	}
	uploads.Register(mux, sessions)
	mux.Handle("GET /app.css", security.Static(files))
	mux.Handle("GET /files.js", security.Static(files))
	allowed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.Handle("GET /reports", sessions.Require("reports:read")(allowed))
	mux.Handle("GET /admin", sessions.RequireRole("admin")(allowed))
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", security.Static(assets.Public)))
	mux.Handle("GET /app.js", security.Static(files))
	t := template.Must(template.ParseFS(assets.Files, "toggle.html"))
	template.Must(t.ParseFS(files, "index.html"))
	mux.Handle("GET /{$}", shanraq.HTML(t, "index.html", func(*http.Request) (string, error) { return inbox, nil }))
	return security.Protect(mux)
}

func main() {
	if err := run(); err != nil {
		slog.Error("server", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	inbox, err := os.MkdirTemp("", "shanraq-mail-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(inbox)
	disk, err := storage.NewLocal(filepath.Join(inbox, "uploads"))
	if err != nil {
		return err
	}
	defer disk.Close()
	slog.Info("Shanraq session example", "url", "http://localhost:8082")
	return shanraq.ListenAndServe(ctx, "127.0.0.1:8082", routes(inbox, disk))
}
