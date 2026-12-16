package view

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"sync"
	"time"

	"shanraq.com"
)

// StaticHTML renders a public, request-independent template once on first use.
// Every GET and HEAD shares the same bytes and ETag until the handler is replaced.
// Keep data and functions immutable. Use shanraq.HTML for sessions, nonces,
// form tokens, live data or anything that depends on the viewer.
// A template error also persists until the handler is replaced.
func StaticHTML(t *template.Template, name string, data any) http.HandlerFunc {
	type page struct {
		body       []byte
		etag, size string
	}
	render := sync.OnceValues(func() (page, error) {
		var buf bytes.Buffer
		if err := t.ExecuteTemplate(&buf, name, data); err != nil {
			return page{}, err
		}
		body := buf.Bytes()
		return page{body, fmt.Sprintf("\"%x\"", sha256.Sum256(body)), strconv.Itoa(len(body))}, nil
	})
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p, err := render()
		if err != nil {
			shanraq.WriteError(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("ETag", p.etag)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Let net/http evaluate byte ranges and validators. A plain GET
		// can write the immutable slice directly without a copy buffer.
		if r.Method == http.MethodHead || r.Header.Get("Range") != "" ||
			r.Header.Get("If-Match") != "" || r.Header.Get("If-None-Match") != "" {
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(p.body))
			return
		}
		w.Header().Set("Accept-Ranges", "bytes")
		if w.Header().Get("Content-Encoding") == "" {
			w.Header().Set("Content-Length", p.size)
		}
		_, _ = w.Write(p.body)
	}
}
