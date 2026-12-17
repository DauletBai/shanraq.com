package shanraq

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"shanraq.com/config"
	"shanraq.com/observe"
)

func TestMonitoredHandler(t *testing.T) {
	m := observe.New(observe.Options{})
	cfg := config.HTTP{Production: true, AllowedHosts: []string{"example.org"}}
	calls := 0
	h := monitoredHandler(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if observe.RequestID(r.Context()) == "" {
			t.Error("missing request ID")
		}
		w.WriteHeader(http.StatusAccepted)
	}), m)
	for _, host := range []string{"example.org", "other.example"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "https://"+host+"/", nil))
	}
	s := m.Snapshot()
	if calls != 1 || s.Requests != 2 || s.Status[2] != 1 || s.Status[4] != 1 || s.InFlight != 0 {
		t.Fatalf("calls=%d snapshot=%+v", calls, s)
	}
}

func TestMonitoredLookup(t *testing.T) {
	var logs bytes.Buffer
	monitor := observe.New(observe.Options{
		Logger: slog.New(slog.NewJSONHandler(&logs, nil)), AccessLog: true,
	})
	var mux Mux
	var calls int
	type key struct{}
	GetJSON(&mux, "/items/{id}", func(ctx context.Context, id string) (string, error) {
		calls++
		if observe.RequestID(ctx) == "" || ctx.Value(key{}) != "outer" || ctx.Err() != context.Canceled {
			t.Error("lost parent context or request ID")
		}
		switch id {
		case "invalid":
			return "", &Problem{Status: 422, Code: "validation_failed", Fields: map[string]string{"id": "invalid"}}
		case "panic":
			panic("private detail")
		}
		return id, nil
	})
	GetJSON(&mux, "/items/latest", func(_ context.Context, value string) (string, error) {
		if value != "" {
			t.Error("literal received a parameter")
		}
		return "literal", nil
	})
	// Registrations outside Mux.Handle must still take precedence.
	mux.ServeMux.HandleFunc("HEAD /items/special", func(w http.ResponseWriter, r *http.Request) {
		if observe.RequestID(r.Context()) == "" {
			t.Error("lost monitoring on fallback")
		}
		w.WriteHeader(204)
	})
	h := monitoredHandler(config.HTTP{Production: true, AllowedHosts: []string{"example.com"}}, &mux, monitor)
	translated := false
	h = WithValidationMessages(func(r *http.Request, _ map[string]string) (string, map[string]string) {
		translated = true
		if r.PathValue("id") != "invalid" || r.Pattern != "GET /items/{id}" || observe.RequestID(r.Context()) == "" {
			t.Error("missing error metadata")
		}
		return "en", map[string]string{"id": "Invalid ID"}
	})(h)
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), key{}, "outer"))
	cancel()
	for _, tc := range []struct {
		method, path string
		status       int
		want         string
	}{
		{"GET", "/items/42?x=1", 200, `"42"`},
		{"HEAD", "/items/42", 200, ""},
		{"GET", "/items/latest", 200, `"literal"`},
		{"GET", "/items/a%2Fb", 200, `"a/b"`},
		{"GET", "/items//42", 307, ""},
		{"GET", "/items/invalid", 422, "Invalid ID"},
		{"GET", "/items/panic", 500, "internal_error"},
		{"HEAD", "/items/special", 204, ""},
		{"POST", "/items/42", 405, ""},
		{"GET", "http://other.test/items/42", 421, ""},
	} {
		r := httptest.NewRequestWithContext(ctx, tc.method, tc.path, nil)
		r.SetPathValue("id", "outer")
		w := httptest.NewRecorder()
		logs.Reset()
		h.ServeHTTP(w, r)
		id := w.Header().Get("X-Request-Id")
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) || id == "" || w.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s %s: %d %s %v", tc.method, tc.path, w.Code, w.Body, w.Header())
		}
		if r.Pattern != "" || r.PathValue("id") != "outer" || observe.RequestID(r.Context()) != "" {
			t.Errorf("changed caller request for %s", tc.path)
		}
		if !strings.Contains(logs.String(), id) || strings.Contains(logs.String(), "private detail") ||
			(tc.status == 500 && !strings.Contains(logs.String(), `"route":"GET /items/{id}"`)) {
			t.Errorf("unexpected request log %s", logs.String())
		}
	}
	if s := monitor.Snapshot(); !translated || calls != 5 || s.InFlight != 0 || s.Requests != 10 || s.Panics != 1 {
		t.Fatalf("translated=%t calls=%d metrics=%+v", translated, calls, s)
	}
}
