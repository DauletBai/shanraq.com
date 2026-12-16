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
		// Each response owns its header values. Limit the capacity of each
		// slice so Header.Add cannot overwrite a neighbouring field.
		h := w.Header()
		fields := [3]string{"text/html; charset=utf-8", p.etag, "nosniff"}
		h["Content-Type"] = fields[:1:1]
		h["Etag"] = fields[1:2:2]
		h["X-Content-Type-Options"] = fields[2:]
		// Let net/http evaluate byte ranges and validators. A plain GET
		// can write the immutable slice directly without a copy buffer.
		if r.Method == http.MethodHead || r.Header.Get("Range") != "" ||
			r.Header.Get("If-Match") != "" || r.Header.Get("If-None-Match") != "" {
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(p.body))
			return
		}
		transfer := [2]string{"bytes", p.size}
		h["Accept-Ranges"] = transfer[:1:1]
		if h.Get("Content-Encoding") == "" {
			h["Content-Length"] = transfer[1:]
		}
		_, _ = w.Write(p.body[:len(p.body):len(p.body)])
	}
}
