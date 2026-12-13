// Command ratelimit demonstrates three identities for the same request.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"html/template"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"shanraq.com"
	"shanraq.com/assets"
	"shanraq.com/auth"
	"shanraq.com/ratelimit"
	"shanraq.com/security"
)

//go:embed app.css app.js
var public embed.FS

//go:embed index.html
var page string

type client struct{ User, Label, Token string }

// These disposable tokens only access an empty response in this local demo.
func clients() []client {
	list := []client{{User: "Sam", Label: "A"}, {User: "Sam", Label: "B"}, {User: "Aida", Label: "C"}}
	for i := range list {
		var secret [32]byte
		rand.Read(secret[:])
		list[i].Token = base64.RawURLEncoding.EncodeToString(secret[:])
	}
	return list
}

func routes(list []client) http.Handler {
	users := make(map[[32]byte]string)
	for _, c := range list {
		users[sha256.Sum256([]byte(c.Token))] = c.User
	}
	verify := auth.Require(func(ctx context.Context, digest [32]byte) (auth.Principal, error) {
		user, ok := users[digest]
		if !ok {
			return auth.Principal{}, auth.ErrInvalid
		}
		return auth.Principal{Subject: user, Expires: time.Now().Add(time.Hour)}, nil
	})
	view := template.Must(template.New("page").ParseFS(assets.Files, "toggle.html"))
	template.Must(view.Parse(page))
	mux := http.NewServeMux()
	mux.Handle("GET /app.css", security.Static(public))
	mux.Handle("GET /app.js", security.Static(public))
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", security.Static(assets.Public)))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if err := view.Execute(w, list); err != nil {
			log.Print(err)
		}
	})
	limits := ratelimit.NewMemory(100)
	policy := ratelimit.Policy{Name: "demo", Every: 2 * time.Second, Burst: 5}
	endpoint := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.Handle("GET /api/user", shanraq.Chain(endpoint, verify, limits.HTTP(policy, ratelimit.ByUser)))
	mux.Handle("GET /api/key", shanraq.Chain(endpoint, verify, limits.HTTP(policy, ratelimit.ByAPIKey)))
	mux.Handle("GET /api/ip", shanraq.Chain(endpoint, limits.HTTP(policy, ratelimit.ByIP), verify))
	return security.Protect(mux)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Print("Rate limit demo at http://localhost:8084")
	if err := shanraq.ListenAndServe(ctx, "127.0.0.1:8084", routes(clients())); err != nil {
		log.Fatal(err)
	}
}
