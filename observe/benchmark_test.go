package observe_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"shanraq.com"
	"shanraq.com/observe"
	"shanraq.com/security"
)

type item struct {
	ID string `json:"id"`
}

func application() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /items/{id}", shanraq.JSON(200, func(r *http.Request) (item, error) {
		return item{r.PathValue("id")}, nil
	}))
	return mux
}

// Reuse the transport, never router state. Check the real response before timing.
type sink struct{ header http.Header }

func (s *sink) Header() http.Header         { return s.header }
func (s *sink) WriteHeader(int)             {}
func (s *sink) Write(p []byte) (int, error) { return len(p), nil }

func runHTTP(b *testing.B, h http.Handler) {
	const path = "/items/42"
	check := httptest.NewRecorder()
	h.ServeHTTP(check, httptest.NewRequest("GET", path, nil))
	if check.Code != 200 || strings.TrimSpace(check.Body.String()) != `{"id":"42"}` ||
		!strings.HasPrefix(check.Header().Get("Content-Type"), "application/json") || check.Header().Get("X-Content-Type-Options") != "nosniff" {
		b.Fatalf("unexpected response %d %v %q", check.Code, check.Header(), check.Body.String())
	}
	base := httptest.NewRequest("GET", path, nil)
	r := new(http.Request)
	w := &sink{make(http.Header)}
	b.ReportAllocs()
	for b.Loop() {
		*r = *base
		clear(w.header)
		h.ServeHTTP(w, r)
	}
}

func BenchmarkHTTP(b *testing.B) {
	h := application()
	m := observe.New(observe.Options{})
	logged := observe.New(observe.Options{AccessLog: true, Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))})
	for _, tc := range []struct {
		name    string
		handler http.Handler
	}{
		{"Bare", h}, {"Measure", m.Measure(h)}, {"HTTP", m.HTTP(h)}, {"JSONLog", logged.HTTP(h)},
		{"Protected", security.Protect(h)},
	} {
		b.Run(tc.name, func(b *testing.B) { runHTTP(b, tc.handler) })
	}
}
