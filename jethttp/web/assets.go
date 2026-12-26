package web

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"path"
	template "shanraq.com/jettmpl/layout"
	"strings"
	"unicode/utf8"
)

// Asset precomputes the validator once. Data must stay immutable.
func Asset(kind string, data []byte) Handler {
	return asset(kind, data, false)
}

// DirectHTML snapshots a trusted, pre-rendered public document at registration.
// It does no escaping. As with DirectPage, live middleware may change headers
// and read BytesWritten but must not inspect or transform Body.
func DirectHTML(data []byte) Handler {
	if len(data) > maxBufferedBody || !utf8.Valid(data) {
		panic("web: invalid static HTML document")
	}
	return asset("text/html; charset=utf-8", append([]byte{}, data...), true)
}

func asset(kind string, data []byte, direct bool) Handler {
	tag := fmt.Sprintf("\"%x\"", sha256.Sum256(data))
	return func(w *Response, r *Request) {
		w.Header().Set("Content-Type", kind)
		w.Header().Set("ETag", tag)
		w.Header().Set("Cache-Control", "public, no-cache")
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(304)
			return
		}
		if direct && w.out != nil {
			if w.page != nil || w.sent || w.err != nil || w.Body.Len() != 0 || len(data) > maxBufferedBody {
				w.err = io.ErrShortWrite
				return
			}
			w.page = data
			return
		}
		w.Write(data)
	}
}

// Render writes a complete dynamic HTML document to a fresh buffered response.
// On template failure the client receives only a generic error, even if the
// template emitted private content before failing. Call before streaming.
func Render(w *Response, code int, t *template.Template, name string, data any) {
	if w.sent || w.page != nil || w.err != nil || w.Body.Len() != 0 {
		w.err = io.ErrUnexpectedEOF
		return
	}
	if t == nil || t.ExecuteTemplate(w, name, data) != nil || !utf8.Valid(w.Body.Bytes()) {
		w.Body.Reset()
		// A render exceeding the buffered response limit has sent no bytes.
		w.err = nil
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Del("ETag")
		Error(w, "Internal server error", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
}

// Page renders an immutable public page when registering the route.
func Page(t *template.Template, name string, value any) Handler {
	return page(t, name, value, false)
}

// DirectPage serves a pre-rendered public page without copying its body into
// each live Response. Middleware may edit headers and read BytesWritten, but
// must not inspect or transform Body. Detached responses still capture a copy.
func DirectPage(t *template.Template, name string, value any) Handler {
	return page(t, name, value, true)
}

func page(t *template.Template, name string, value any, direct bool) Handler {
	var b bytes.Buffer
	if err := t.ExecuteTemplate(&b, name, value); err != nil {
		panic(err)
	}
	return asset("text/html; charset=utf-8", b.Bytes(), direct)
}

// Assets registers exact paths from a public-only filesystem.
func (m *Routes) Assets(prefix string, files fs.FS) error {
	types := map[string]string{".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".json": "application/json", ".csv": "text/csv; charset=utf-8", ".webp": "image/webp", ".woff2": "font/woff2", ".ico": "image/x-icon", ".txt": "text/plain; charset=utf-8", ".zip": "application/zip", ".pdf": "application/pdf"}
	return fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name != "." && strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		kind := types[path.Ext(name)]
		if !entry.Type().IsRegular() || kind == "" {
			return fmt.Errorf("unsupported public asset %q", name)
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		m.Handle("GET "+prefix+name, Asset(kind, data))
		return nil
	})
}
