package readhttp_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"shanraq.com"
	"shanraq.com/readhttp"
)

func TestPublicRoutes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		batch bool
	}{{"direct", false}, {"batched", true}} {
		t.Run(tc.name, func(t *testing.T) { testPublicRoutes(t, tc.batch) })
	}
}

func testPublicRoutes(t *testing.T, batch bool) {
	m := &readhttp.PublicMux{BatchWrites: batch}
	ids := make(chan string, 16)
	contexts := make(chan context.Context, 16)
	readhttp.GetJSON(m, "/products/{id}", func(ctx context.Context, id string) (string, error) {
		ids <- id
		contexts <- ctx
		_ = ctx.Done()
		return id, nil
	})
	for _, path := range []string{"/", "/products/new"} {
		readhttp.GetJSON(m, path, func(_ context.Context, id string) (string, error) {
			return path + id, nil
		})
	}
	_, dial := start(t, m)
	c := dial()
	reader := bufio.NewReader(c)
	cases := []struct {
		method, path, header string
		status               int
		body                 string
	}{
		{"GET", "/products/one", "", 200, `"one"`},
		{"GET", "/products/two?q=x", "", 200, `"two"`},
		{"HEAD", "/products/xyz", "", 200, ""},
		{"GET", "/products/new", "", 200, `"/products/new"`},
		{"GET", "/", "", 200, `"/"`},
		{"GET", "/products/a%2Fb", "", 200, `"a/b"`},
		{"GET", "/products/three", "Cookie: theme=light\r\n", 200, `"three"`},
		{"GET", "/products/four", "", 200, `"four"`},
		{"GET", "/products/.", "", 0, ""},
		{"GET", "/products/..", "", 0, ""},
		{"GET", "/products//xyz", "", 0, ""},
		{"GET", "/products/", "", 404, ""},
		{"GET", "/products/x/y", "", 404, ""},
		{"GET", "/products/end", "Connection: close\r\n", 200, `"end"`},
	}
	var pipeline strings.Builder
	for _, tc := range cases {
		pipeline.WriteString(tc.method + " " + tc.path + " HTTP/1.1\r\nHost: test\r\n" + tc.header + "\r\n")
	}
	if _, err := io.WriteString(c, pipeline.String()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		res, body := receive(t, reader, tc.method)
		if tc.status == 0 {
			want := httptest.NewRecorder()
			m.ServeHTTP(want, httptest.NewRequest(tc.method, tc.path, nil))
			if res.StatusCode != want.Code || res.Header.Get("Location") != want.Header().Get("Location") {
				t.Fatalf("redirect mismatch for %s", tc.path)
			}
			continue
		}
		if res.StatusCode != tc.status || tc.status == 200 && (body != tc.body || res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("Content-Type") != "application/json") {
			t.Fatalf("%s %s got %d %q", tc.method, tc.path, res.StatusCode, body)
		}
		if tc.method == "HEAD" && res.ContentLength != 5 {
			t.Fatal("wrong representation length")
		}
	}
	want := []string{"one", "two", "xyz", "a/b", "three", "four", "end"}
	if len(ids) != len(want) {
		t.Fatalf("handler called %d times", len(ids))
	}
	for _, id := range want {
		if <-ids != id || (<-contexts).Err() != context.Canceled {
			t.Fatalf("retained value or context changed for %q", id)
		}
	}
}

func TestPublicBatchFlushBeforeRead(t *testing.T) {
	m := &readhttp.PublicMux{BatchWrites: true}
	readhttp.GetJSON(m, "/{id}", func(_ context.Context, id string) (string, error) { return id, nil })
	_, dial := start(t, m)
	c := dial()
	br := bufio.NewReader(c)
	const suffix = " HTTP/1.1\r\nHost: test\r\n\r\n"
	if _, err := io.WriteString(c, "GET /a"+suffix+"GET /b"+suffix+"GET /c"+suffix+"GET /d"); err != nil {
		t.Fatal(err)
	}
	// The client won't send the rest until it receives all completed replies.
	for _, want := range []string{`"a"`, `"b"`, `"c"`, `"d"`} {
		if want == `"d"` {
			if _, err := io.WriteString(c, suffix); err != nil {
				t.Fatal(err)
			}
		}
		if _, got := receive(t, br, "GET"); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

func TestPublicErrors(t *testing.T) {
	m := new(readhttp.PublicMux)
	var calls atomic.Int32
	readhttp.GetJSON(m, "/books/{id}", func(_ context.Context, id string) (string, error) {
		calls.Add(1)
		if id == "missing" {
			return "", &shanraq.Problem{Status: 404, Code: "missing"}
		}
		return id, nil
	})
	m.OnError = func(w http.ResponseWriter, r *http.Request, err error) {
		if r.Pattern != "GET /books/{id}" || r.PathValue("id") != "missing" || r.URL.RawQuery != "q=1" ||
			r.UserAgent() != "test" || r.Host != "local" || r.RemoteAddr == "" || r.Context().Err() != nil {
			t.Error("incomplete error request")
		}
		shanraq.WriteError(w, r, err)
	}
	_, dial := start(t, m)
	c := dial()
	reader := bufio.NewReader(c)
	for _, id := range []string{"missing", "missing", "ok"} {
		io.WriteString(c, "GET /books/"+id+"?q=1 HTTP/1.1\r\nHost: local\r\nUser-Agent: test\r\n\r\n")
		res, body := receive(t, reader, "GET")
		if id == "missing" {
			if res.StatusCode != 404 || body != `{"error":"missing"}` || res.Header.Get("Cache-Control") != "no-store" {
				t.Fatalf("unexpected error %d %q", res.StatusCode, body)
			}
		} else if res.StatusCode != 200 || body != `"ok"` {
			t.Fatal("failed to recover after error")
		}
	}
	if calls.Load() != 3 {
		t.Fatal("handler was replayed")
	}
}

type protectedMux struct{ *readhttp.PublicMux }

func (m protectedMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Access") != "yes" {
		w.WriteHeader(403)
		return
	}
	m.PublicMux.ServeHTTP(w, r)
}

func TestPublicMiddleware(t *testing.T) {
	m := new(readhttp.PublicMux)
	readhttp.GetJSON(m, "/data", func(context.Context, string) (string, error) { return "value", nil })
	_, dial := start(t, protectedMux{m})
	c := dial()
	br := bufio.NewReader(c)
	for _, allow := range []bool{false, false, true, false} {
		header, want := "", 403
		if allow {
			header, want = "X-Access: yes\r\n", 200
		}
		io.WriteString(c, "GET /data HTTP/1.1\r\nHost: local\r\n"+header+"\r\n")
		res, _ := receive(t, br, "GET")
		if res.StatusCode != want {
			t.Fatalf("got %d, want %d", res.StatusCode, want)
		}
	}
}

func TestPublicDefaultError(t *testing.T) {
	m := new(readhttp.PublicMux)
	readhttp.GetJSON(m, "/fail", func(context.Context, string) (string, error) { return "", errors.New("private") })
	readhttp.GetJSON(m, "/invalid", func(context.Context, string) (string, error) { return "\xff", nil })
	for _, p := range []string{"/fail", "/invalid"} {
		w := httptest.NewRecorder()
		m.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != 500 || w.Body.String() != `{"error":"internal_error"}` || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected error %d %s", w.Code, w.Body)
		}
	}
}

func TestPublicInvalidPatterns(t *testing.T) {
	for _, pattern := range []string{"", "products", "/a/", "/a//b", "/a/..", "/a/{id}/b", "/{id}/{other}", "/a/{$}", "/{rest...}", "/prefix{id}", "/a/%62", "/a?x", "/{id}"} {
		t.Run(pattern, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("accepted invalid or conflicting route")
				}
			}()
			m := new(readhttp.PublicMux)
			fn := func(context.Context, string) (string, error) { return "", nil }
			readhttp.GetJSON(m, "/{key}", fn)
			readhttp.GetJSON(m, pattern, fn)
		})
	}
}
