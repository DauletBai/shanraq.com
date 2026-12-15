package dev

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"shanraq.com/assets"
	"shanraq.com/internal/proxy"
	"shanraq.com/internal/webpolicy"
)

//go:embed error.html
var errorHTML string

//go:embed error.css
var errorCSS string

//go:embed refresh.js
var refresh string

var page = template.Must(template.New("error").Parse(errorHTML))

type revision struct {
	id      int
	proxy   *httputil.ReverseProxy
	failure string
	source  string
}

type preview struct {
	current atomic.Pointer[revision]
}

func (p *preview) replace(id int, app *process, failure, source string) {
	v := &revision{id: id, failure: failure, source: source}
	if app != nil {
		v.proxy = &httputil.ReverseProxy{
			// Keep connections and scratch buffers local to this revision.
			Transport:  &http.Transport{MaxIdleConnsPerHost: 16, IdleConnTimeout: 10 * time.Second},
			BufferPool: make(proxy.Buffers, 16),
			Rewrite: func(r *httputil.ProxyRequest) {
				r.Out.URL.Scheme = "http"
				r.Out.URL.Host = app.addr
				r.Out.Host = r.In.Host
				r.Out.Header.Set("Accept-Encoding", "identity")
			},
			ModifyResponse: v.modify,
		}
	}
	if old := p.current.Swap(v); old != nil && old.proxy != nil {
		old.proxy.Transport.(*http.Transport).CloseIdleConnections()
	}
}

func browser(r *http.Request) bool {
	return r.Method == "GET" && strings.Contains(r.Header.Get("Accept"), "text/html") && r.URL.Path != "/api" && !strings.HasPrefix(r.URL.Path, "/api/")
}

func (p *preview) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	v := p.current.Load()
	if v == nil {
		v = &revision{failure: "Building your application"}
	}
	if strings.HasPrefix(r.URL.Path, "/__shnrq/") {
		webpolicy.Apply(w.Header())
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/__shnrq/version":
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, v.id)
		case "/__shnrq/refresh.js":
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, refresh)
		case "/__shnrq/error.css":
			w.Header().Set("Content-Type", "text/css")
			io.WriteString(w, errorCSS)
		case "/__shnrq/logo.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			b, _ := assets.Public.ReadFile("brand/shanraq.svg")
			w.Write(b)
		default:
			http.NotFound(w, r)
		}
		return
	}
	if v.proxy == nil || v.failure != "" && browser(r) {
		webpolicy.Apply(w.Header())
		w.Header().Set("Cache-Control", "no-store")
		if !browser(r) {
			http.Error(w, "application unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(503)
		w.Write(v.render(503, v.failure, ""))
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		w = streamPreview{w}
	}
	v.proxy.ServeHTTP(w, r)
}

func (v *revision) render(status int, title, id string) []byte {
	var out bytes.Buffer
	data := struct {
		Status, Version          int
		Title, RequestID, Source string
	}{status, v.id, title, id, v.source}
	if err := page.Execute(&out, data); err != nil {
		return []byte("Development error")
	}
	return out.Bytes()
}

type body struct {
	io.Reader
	io.Closer
}

func (v *revision) modify(res *http.Response) error {
	if !browser(res.Request) || res.Header.Get("Content-Disposition") != "" || res.Header.Get("Content-Encoding") != "" {
		return nil
	}
	kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	switch {
	case res.StatusCode == 404 || res.StatusCode == 405 || res.StatusCode == 500:
		data := v.render(res.StatusCode, http.StatusText(res.StatusCode), res.Header.Get("X-Request-ID"))
		res.Body.Close()
		res.Body = io.NopCloser(bytes.NewReader(data))
		res.ContentLength = int64(len(data))
		res.Header.Set("Content-Type", "text/html; charset=utf-8")
	case res.StatusCode == 200 && kind == "text/html":
		// Append a same-origin deferred script without buffering the page.
		script := fmt.Sprintf(`<script src="/__shnrq/refresh.js" data-version="%d" defer></script>`, v.id)
		res.Body = body{io.MultiReader(res.Body, strings.NewReader(script)), res.Body}
		if res.ContentLength >= 0 {
			res.ContentLength += int64(len(script))
		}
	default:
		return nil
	}
	if res.ContentLength >= 0 {
		res.Header.Set("Content-Length", strconv.FormatInt(res.ContentLength, 10))
	}
	res.Header.Set("Cache-Control", "no-store")
	res.Header.Del("ETag")
	res.Header.Del("Last-Modified")
	return nil
}

// Refresh the development proxy's write deadline on each SSE chunk.
type streamPreview struct{ http.ResponseWriter }

func (w streamPreview) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w streamPreview) Write(b []byte) (int, error) {
	if strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") {
		ctl := http.NewResponseController(w.ResponseWriter)
		if err := ctl.SetWriteDeadline(time.Now().Add(30 * time.Second)); err != nil {
			return 0, err
		}
	}
	return w.ResponseWriter.Write(b)
}
