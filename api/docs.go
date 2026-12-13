package api

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"net/http"

	"shanraq.com/assets"
	"shanraq.com/security"
)

//go:embed ui/*
var ui embed.FS

// Export writes the same document served by Docs to a file or stdout.
func (a *API) Export(dst io.Writer) error {
	data, err := a.OpenAPI()
	if err != nil {
		return err
	}
	_, err = dst.Write(append(data, '\n'))
	return err
}

// Docs mounts an interactive client and a precomputed specification. Call
// once after all resources have been registered, on a development mux.
func (a *API) Docs() {
	var spec, html bytes.Buffer
	if err := a.Export(&spec); err != nil {
		panic(err)
	}
	page := template.Must(template.ParseFS(assets.Files, "toggle.html"))
	template.Must(page.ParseFS(ui, "ui/index.html"))
	if err := page.ExecuteTemplate(&html, "index.html", a.title); err != nil {
		panic(err)
	}
	for path, b := range map[string]struct {
		media string
		data  []byte
	}{
		"/openapi.json": {"application/json", spec.Bytes()},
		"/api/docs":     {"text/html; charset=utf-8", html.Bytes()},
	} {
		a.mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", b.media)
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(b.data)
		})
	}
	for _, file := range []string{"explorer.css", "explorer.js"} {
		a.mux.Handle("GET /api/docs/ui/"+file, http.StripPrefix("/api/docs/", security.Static(ui)))
	}
	a.mux.Handle("GET /api/docs/assets/", http.StripPrefix("/api/docs/assets/", security.Static(assets.Public)))
}
