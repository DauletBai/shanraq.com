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
	"shanraq.com/internal/respond"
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
		h := w.Header()
		if respond.MatchesImmutable(r, p.etag) {
			fields := [2]string{p.etag, "nosniff"}
			h["Etag"] = fields[:1:1]
			h["X-Content-Type-Options"] = fields[1:]
			respond.NotModified(w)
			return
		}
		// Reserve transfer headers only on a plain GET. Each response owns
		// one backing array with capacity-limited slices for Header.Add.
		const media = "text/html; charset=utf-8"
		if r.Method == http.MethodHead || r.Header.Get("Range") != "" ||
			r.Header.Get("If-Match") != "" || r.Header.Get("If-None-Match") != "" {
			fields := [3]string{media, p.etag, "nosniff"}
			h["Content-Type"] = fields[:1:1]
			h["Etag"] = fields[1:2:2]
			h["X-Content-Type-Options"] = fields[2:]
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(p.body))
			return
		}
		fields := [5]string{media, p.etag, "nosniff", "bytes", p.size}
		h["Content-Type"] = fields[:1:1]
		h["Etag"] = fields[1:2:2]
		h["X-Content-Type-Options"] = fields[2:3:3]
		h["Accept-Ranges"] = fields[3:4:4]
		if h.Get("Content-Encoding") == "" {
			h["Content-Length"] = fields[4:]
		}
		_, _ = w.Write(p.body[:len(p.body):len(p.body)])
	}
}
