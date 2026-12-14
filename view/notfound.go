package view

import (
	"net/http"
	"strings"

	"shanraq.com"
)

// WithNotFound shows a custom page for unmatched browser navigations.
// Matched handlers, API requests and method errors retain their own responses.
func WithNotFound(mux *shanraq.Mux, page http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == "GET" || r.Method == "HEAD") &&
			r.URL.Path != "/api" && !strings.HasPrefix(r.URL.Path, "/api/") &&
			strings.HasPrefix(r.Header.Get("Accept"), "text/html") {
			if fallback, pattern := mux.Handler(r); pattern == "" {
				// ServeMux also returns an empty pattern for 405 responses.
				out := &missingWriter{ResponseWriter: w}
				fallback.ServeHTTP(out, r)
				if out.missing {
					w.Header().Del("Content-Type")
					w.Header().Set("Cache-Control", "no-store")
					page.ServeHTTP(&notFoundStatus{ResponseWriter: w}, r)
				}
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

type missingWriter struct {
	http.ResponseWriter
	missing bool
}

func (w *missingWriter) WriteHeader(status int) {
	w.missing = status == http.StatusNotFound
	if !w.missing {
		w.ResponseWriter.WriteHeader(status)
	}
}

func (w *missingWriter) Write(b []byte) (int, error) {
	if w.missing {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

type notFoundStatus struct {
	http.ResponseWriter
	sent bool
}

func (w *notFoundStatus) WriteHeader(status int) {
	if w.sent {
		return
	}
	w.sent = true
	if status == http.StatusOK {
		status = http.StatusNotFound
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *notFoundStatus) Write(b []byte) (int, error) {
	if !w.sent {
		w.WriteHeader(http.StatusNotFound)
	}
	return w.ResponseWriter.Write(b)
}
