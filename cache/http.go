package cache

import (
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"shanraq.com/internal/webpolicy"
)

// HTTPOptions configures a public GET endpoint. MaxBytes defaults to 1 MiB.
type HTTPOptions struct {
	TTL      time.Duration
	Tags     []string
	MaxBytes int
}

type response struct {
	Header  http.Header
	Body    []byte
	Created time.Time
}

var bypass = errors.New("cache: response is not shareable")

// HTTP caches small 200 responses explicitly marked Cache-Control: public.
// Mount only on public routes, inside authentication and request middleware.
// Responses that vary by user must never be marked public.
func HTTP(c *Cache, opts HTTPOptions) func(http.Handler) http.Handler {
	if err := validate(opts.TTL, opts.Tags); err != nil {
		panic(err)
	}
	if opts.MaxBytes < 0 {
		panic("cache: negative response limit")
	}
	if opts.MaxBytes == 0 {
		opts.MaxBytes = 1 << 20
	}
	opts.Tags = slices.Clone(opts.Tags)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !eligible(r) || w.Header().Get("Cache-Control") != "" || w.Header().Values("Set-Cookie") != nil {
				next.ServeHTTP(w, r)
				return
			}
			served := false
			data, err := c.remember(r.Context(), httpKey(r), opts.TTL, opts.Tags, func() ([]byte, error) {
				served = true
				capture := &recorder{ResponseWriter: w, limit: opts.MaxBytes}
				w.Header().Set("X-Cache", "MISS")
				next.ServeHTTP(capture, r)
				if !capture.keep || !public(w.Header()) {
					return nil, bypass
				}
				return json.Marshal(capture.saved)
			})
			if served || r.Context().Err() != nil {
				return
			}
			var hit response
			if err != nil || json.Unmarshal(data, &hit) != nil || !public(hit.Header) || len(hit.Body) > opts.MaxBytes {
				// Private or failed loads must run independently for every waiter.
				next.ServeHTTP(w, r)
				return
			}
			for name, values := range hit.Header {
				if name == "X-Request-Id" || webpolicy.Default(name, values) && w.Header().Get(name) != "" {
					continue
				}
				w.Header()[name] = values
			}
			w.Header().Set("Age", strconv.FormatInt(max(0, int64(time.Since(hit.Created)/time.Second)), 10))
			w.Header().Set("X-Cache", "HIT")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(hit.Body)
		})
	}
}

func eligible(r *http.Request) bool {
	if r.Method != "GET" || r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
		return false
	}
	for name := range r.Header {
		switch strings.ToLower(name) {
		case "authorization", "proxy-authorization", "cookie", "cache-control", "pragma", "range", "upgrade", "if-none-match", "if-match", "if-modified-since", "if-unmodified-since", "if-range":
			return false
		}
	}
	return true
}

func httpKey(r *http.Request) string {
	h := sha256.New()
	fmt.Fprintf(h, "%t %q %q", r.TLS != nil, r.Host, r.URL.RequestURI())
	for _, name := range []string{"Accept", "Accept-Language", "Accept-Encoding"} {
		fmt.Fprintf(h, " %q", r.Header.Values(name))
	}
	return fmt.Sprintf("http:%x", h.Sum(nil))
}

// Restrict replay to representation metadata. Reject cookies, trailers,
// unsupported freshness directives and arbitrary per-request headers.
func public(h http.Header) bool {
	cc := h.Values("Cache-Control")
	if len(cc) != 1 || !strings.EqualFold(strings.TrimSpace(cc[0]), "public") {
		return false
	}
	for name, values := range h {
		switch name {
		case "X-Request-Id", "Content-Type", "Content-Length", "Content-Encoding", "Content-Language", "Cache-Control", "Etag", "Last-Modified", "X-Cache":
		case "Vary":
			for _, line := range values {
				for field := range strings.SplitSeq(line, ",") {
					switch strings.ToLower(strings.TrimSpace(field)) {
					case "accept", "accept-language", "accept-encoding":
					default:
						return false
					}
				}
			}
		default:
			if !webpolicy.Default(name, values) {
				return false
			}
		}
	}
	return true
}

// Stream to the original caller even if the cache is unavailable or full.
type recorder struct {
	http.ResponseWriter
	limit         int
	started, keep bool
	saved         response
}

func (w *recorder) WriteHeader(status int) {
	if !w.started {
		w.started = true
		w.keep = status == http.StatusOK && public(w.Header())
		if w.keep {
			w.saved.Header = w.Header().Clone()
			w.saved.Header.Del("X-Request-ID")
			w.saved.Created = time.Now()
		}
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *recorder) Write(p []byte) (int, error) {
	if !w.started {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(p)
	if err != nil || n != len(p) || n > w.limit-len(w.saved.Body) {
		w.keep = false
	}
	if w.keep {
		w.saved.Body = append(w.saved.Body, p...)
	}
	return n, err
}

func (w *recorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *recorder) FlushError() error {
	w.started = true
	w.keep = false
	return http.NewResponseController(w.ResponseWriter).Flush()
}
func (w *recorder) Flush() { _ = w.FlushError() }
