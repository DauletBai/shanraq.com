// Command cache demonstrates independent response and query lifetimes.
package main

import (
	"context"
	"embed"
	"html/template"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"shanraq.com"
	"shanraq.com/assets"
	"shanraq.com/cache"
	"shanraq.com/security"
)

//go:embed app.css app.js
var public embed.FS

//go:embed index.html
var page string

type report struct {
	Cups   int
	Query  int64
	Render int64
}

func routes(c *cache.Cache) http.Handler {
	view := template.Must(template.New("page").ParseFS(assets.Files, "toggle.html"))
	template.Must(view.Parse(page))
	mux := http.NewServeMux()
	mux.Handle("GET /app.css", security.Static(public))
	mux.Handle("GET /app.js", security.Static(public))
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", security.Static(assets.Public)))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if err := view.Execute(w, nil); err != nil {
			log.Print(err)
		}
	})
	var queries, renders atomic.Int64
	load := func(ctx context.Context) (report, error) {
		// Simulate a slow aggregate without requiring a database.
		select {
		case <-ctx.Done():
			return report{}, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
		result := report{Query: queries.Add(1)}
		for _, cups := range []int{42, 31, 28, 19} {
			result.Cups += cups
		}
		return result, nil
	}
	api := shanraq.JSON(http.StatusOK, func(r *http.Request) (report, error) {
		result, err := cache.Remember(r.Context(), c, "sales:total", time.Minute, load, "sales")
		if err == nil {
			result.Render = renders.Add(1)
		}
		return result, err
	})
	responses := cache.HTTP(c, cache.HTTPOptions{TTL: 10 * time.Second, Tags: []string{"sales"}})
	mux.Handle("GET /api/report", responses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public")
		api(w, r)
	})))
	mux.HandleFunc("POST /invalidate", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Shanraq-Request") != "1" {
			http.Error(w, "Missing request header", http.StatusForbidden)
			return
		}
		if err := c.Invalidate(r.Context(), "sales"); err != nil {
			shanraq.WriteError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return security.Protect(mux)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c := cache.NewMemory(64)
	go func() {
		if err := c.RunCleanup(ctx, time.Minute); err != nil && ctx.Err() == nil {
			log.Print(err)
		}
	}()
	log.Print("Cache demo at http://localhost:8083")
	if err := shanraq.ListenAndServe(ctx, "127.0.0.1:8083", routes(c)); err != nil {
		log.Fatal(err)
	}
}
