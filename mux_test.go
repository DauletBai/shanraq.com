package shanraq_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"shanraq.com"
	"shanraq.com/config"
	"shanraq.com/observe"
	"shanraq.com/readhttp"
)

func TestMuxPatterns(t *testing.T) {
	var mux shanraq.Mux
	mux.HandleFunc("GET /items/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Item", r.PathValue("id"))
	})
	mux.Handle("DELETE /items/{id}", http.NotFoundHandler())
	patterns := mux.Patterns()
	if !slices.Equal(patterns, []string{"DELETE /items/{id}", "GET /items/{id}"}) {
		t.Fatal(patterns)
	}
	patterns[0] = "changed"
	if mux.Patterns()[0] != "DELETE /items/{id}" {
		t.Fatal("patterns are not a snapshot")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("HEAD", "/items/42", nil))
	if w.Header().Get("Item") != "42" {
		t.Fatal("net/http path and method semantics changed")
	}
}

func TestLookupWithFullMiddleware(t *testing.T) {
	var mux shanraq.Mux
	calls := 0
	shanraq.GetJSON(&mux, "/items/{id}", func(ctx context.Context, id string) (string, error) {
		calls++
		if observe.RequestID(ctx) == "" || ctx.Err() != context.Canceled {
			t.Fatal("lost request context")
		}
		return id, nil
	})
	mux.HandleFunc("GET /items/new", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("HEAD /items/42", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(202) })
	if !slices.Equal(mux.Patterns(), []string{"GET /items/new", "GET /items/{id}", "HEAD /items/42"}) {
		t.Fatal(mux.Patterns())
	}
	h := shanraq.Handler(config.HTTP{Production: true, AllowedHosts: []string{"example.com"}}, &mux)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/items/a%2Fb?x=1", 200}, {"GET", "/items/new", 204}, {"HEAD", "/items/42", 202},
		{"POST", "/items/42", 405}, {"GET", "/items//42", http.StatusTemporaryRedirect}, {"GET", "http://other.test/items/42", 421},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, tc.method, tc.path, nil))
		if w.Code != tc.status || w.Header().Get("X-Request-ID") == "" || w.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s %s: %d %v", tc.method, tc.path, w.Code, w.Header())
		}
		if tc.status == 200 && w.Body.String() != `"a/b"` {
			t.Error(w.Body.String())
		}
	}
	if calls != 1 {
		t.Fatalf("callback ran %d times", calls)
	}
}

func TestLookupTransports(t *testing.T) {
	standard := http.NewServeMux()
	public := &readhttp.PublicMux{OnError: shanraq.WriteError}
	lookup := func(_ context.Context, id string) (string, error) {
		if id == "missing" {
			return "", &shanraq.Problem{Status: 404, Code: "missing"}
		}
		return id, nil
	}
	for _, path := range []string{"/", "/books/{key}", "/books/latest"} {
		shanraq.GetJSON(standard, path, lookup)
		readhttp.GetJSON(public, path, lookup)
	}
	for _, tc := range []struct {
		method, path string
		status       int
		body         string
	}{
		{"GET", "/", 200, `""`}, {"GET", "/other", 404, ""}, {"HEAD", "/books/42", 200, ""},
		{"GET", "/books/latest", 200, `""`}, {"GET", "/books/a%2Fb", 200, `"a/b"`},
		{"GET", "/books/missing", 404, ""}, {"POST", "/books/42", 405, ""},
	} {
		var previous *httptest.ResponseRecorder
		for _, h := range []http.Handler{standard, public} {
			r := httptest.NewRequest(tc.method, tc.path, nil)
			r.SetPathValue("", "unrelated")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status || tc.body != "" && w.Body.String() != tc.body {
				t.Errorf("%s %s: %d %q", tc.method, tc.path, w.Code, w.Body.String())
			}
			if tc.path == "/books/missing" && (w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Body.String(), "missing")) {
				t.Error("lost problem response")
			}
			if previous != nil && (w.Body.String() != previous.Body.String() || !reflect.DeepEqual(w.Header(), previous.Header())) {
				t.Errorf("different response for %s %s", tc.method, tc.path)
			}
			previous = w
		}
	}
}

func TestMixedLookupDispatch(t *testing.T) {
	var mux shanraq.Mux
	calls := 0
	shanraq.GetJSON(&mux, "/items/{id}", func(ctx context.Context, id string) (string, error) {
		calls++
		if observe.RequestID(ctx) == "" {
			t.Error("missing monitored context")
		}
		if id == "missing" {
			return "", &shanraq.Problem{Status: 404, Code: "missing"}
		}
		return id, nil
	})
	shanraq.GetJSON(&mux, "/items/new", func(_ context.Context, id string) (string, error) {
		return "create" + id, nil
	})
	mux.HandleFunc("POST /items/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "42" || observe.RequestID(r.Context()) == "" {
			t.Error("lost request metadata on POST")
		}
		w.WriteHeader(201)
	})
	// These registrations are invisible to the typed index. They must
	// still take precedence over a matching wildcard or literal.
	mux.ServeMux.HandleFunc("GET restricted.test/items/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(403)
	})
	mux.ServeMux.HandleFunc("HEAD /items/new", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /items/admin", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(401)
	})
	cfg := config.HTTP{Production: true, AllowedHosts: []string{"example.com", "restricted.test"}}
	h := shanraq.Handler(cfg, &mux)
	for _, tc := range []struct {
		method, path string
		status       int
		want         string
	}{
		{"GET", "/items/42?q=x", 200, `"42"`},
		{"GET", "/items/a%2Fb", 200, `"a/b"`},
		{"GET", "/items/new", 200, `"create"`},
		{"GET", "/items/missing", 404, `{"error":"missing"}`},
		{"HEAD", "/items/new", 204, ""},
		{"GET", "/items/admin", 401, ""},
		{"GET", "https://restricted.test/items/42", 403, ""},
		{"GET", "https://restricted.test/items/new", 403, ""},
		{"GET", "https://other.test/items/42", 421, ""},
		{"GET", "/items//42", 307, ""},
		{"POST", "/items/42", 201, ""},
		{"DELETE", "/items/42", 405, ""},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, tc.path, nil)
		h.ServeHTTP(w, r)
		if w.Code != tc.status || tc.want != "" && w.Body.String() != tc.want || w.Header().Get("X-Request-Id") == "" {
			t.Errorf("%s %s: got %d %q", tc.method, tc.path, w.Code, w.Body)
		}
		if r.Pattern != "" || r.PathValue("id") != "" || observe.RequestID(r.Context()) != "" {
			t.Errorf("mutated original request for %s", tc.path)
		}
	}
	if calls != 3 {
		t.Errorf("expected 3 wildcard calls, got %d", calls)
	}
}
