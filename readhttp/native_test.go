package readhttp

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"shanraq.com/internal/respond"
)

func TestNativeReaderIsolation(t *testing.T) {
	var f fallback
	const wire = "GET /items/42 HTTP/1.1\r\nHost: example.test\r\n\r\nread-ahead"
	br := f.borrowReader(strings.NewReader(wire))
	raw, err := br.Peek(len(wire))
	if err != nil || string(raw) != wire {
		t.Fatal("missing buffered request")
	}
	if _, err := br.Discard(7); err != nil {
		t.Fatal(err)
	}
	f.recycleReader(br)
	// This private pool has no other borrowers. Check both the consumed
	// prefix and the unread suffix before another connection can reuse it.
	if !bytes.Equal(raw, make([]byte, len(wire))) {
		t.Fatal("recycled reader retained request data")
	}
	next := f.borrowReader(strings.NewReader("second"))
	if data, err := io.ReadAll(next); err != nil || string(data) != "second" {
		t.Fatal("unexpected bytes on next connection")
	}
}

func TestNativeProbePreservesInput(t *testing.T) {
	_, mux := monitoredLookup()
	f := fallback{routes: mux}
	const line = "GET /items/42 HTTP/1.1\r\n"
	const host = "Host: example.test\r\n"
	for _, wire := range []string{
		"G", line + host, line + host + "Accept: application/json\r\n",
		"GET /other HTTP/1.1\r\n" + host + "\r\n",
		"GET /items/42 HTTP/1.0\r\n" + host + "\r\n",
		line + host + "Cookie: secret\r\n\r\n",
		line + host + "Accept: one\r\nAccept: two\r\n\r\n",
		line + host + "User-Agent: one\r\n two\r\n\r\n",
		line + host + "Content-Length: 0\r\n\r\n",
		line + host + "Content-Length: 3\r\n\r\nabc",
		line + host + "Transfer-Encoding: chunked\r\n\r\n0\r\n\r\n",
		line + host + "Accept: " + strings.Repeat("a", 5000) + "\r\n\r\n",
		line + host + "\r",
	} {
		p := requestStream{reader: bufio.NewReader(strings.NewReader(wire))}
		r, n, err := f.lookup(&p, requestMatch{}, 0)
		if err != nil || r != nil || n != 0 {
			t.Fatalf("probe for %.80q: %v %d %v", wire, r, n, err)
		}
		got, err := io.ReadAll(p.reader)
		if err != nil || string(got) != wire {
			t.Fatalf("changed input %.80q", wire)
		}
	}
}

func TestNativePrefixShortReads(t *testing.T) {
	c := &prefixedConn{Conn: &replayConn{}, prefix: []byte("request"), owner: &Server{open: 1}}
	var p [2]byte
	var got strings.Builder
	for {
		n, err := c.Read(p[:])
		got.Write(p[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	c.Close()
	c.Close()
	if c.prefix != nil || got.String() != "request" || c.owner.open != 0 {
		t.Fatal("lost, retained or double-counted transferred data")
	}
}

func TestNativeRouterIdentity(t *testing.T) {
	// Even a previously matched route cannot override a different router.
	h, mux := monitoredLookup()
	other := http.NewServeMux()
	other.HandleFunc("GET /items/42", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	p := requestStream{reader: bufio.NewReader(strings.NewReader("GET /items/42 HTTP/1.1\r\n" + publicHeaders)), scopes: newRequestScopes(t.Context())}
	f := fallback{routes: mux}
	r, _, err := f.lookup(&p, requestMatch{}, 0)
	if err != nil || r == nil || p.scopes.input.Match.Mux != mux {
		t.Fatal("missing preflight", err)
	}
	w := new(response)
	if !p.scopes.serve(h, w, r) || p.scopes.input.Match.Mux != nil || p.scopes.input.Match.Route != nil || w.status != 200 {
		t.Fatal("preflight leaked across requests")
	}
	f.routes = other
	p.reader.Reset(strings.NewReader("GET /items/42 HTTP/1.1\r\n" + publicHeaders))
	m, n, err := p.headers.peek(p.reader)
	if err != nil {
		t.Fatal(err)
	}
	if r, _, err = f.lookup(&p, m, n); err != nil || r != nil {
		t.Fatal("ignored ordinary override", err)
	}
}

func TestNativePrefixConcurrentReads(t *testing.T) {
	const text = "12345678"
	c := &prefixedConn{Conn: &replayConn{}, prefix: []byte(text), owner: &Server{open: 1}}
	results := make(chan byte, len(text))
	for range len(text) {
		go func() {
			var buf [1]byte
			if _, err := io.ReadFull(c, buf[:]); err != nil {
				t.Error(err)
			}
			results <- buf[0]
		}()
	}
	left := text
	for range len(text) {
		left = strings.Replace(left, string(<-results), "", 1)
	}
	if left != "" {
		t.Fatalf("lost bytes %s", left)
	}
}

// Each worker owns a keep-alive stream. All share the same production
// monitor and router. Alternate IDs and verify every response on the wire.
type parallelReplay struct {
	replayConn
	pb       *testing.PB
	requests int
}

func (c *parallelReplay) Read(buf []byte) (int, error) {
	if !c.pb.Next() {
		return 0, io.EOF
	}
	c.left = 1 + c.requests%2
	c.requests++
	return c.replayConn.Read(buf)
}

func BenchmarkNativeConcurrent(b *testing.B) {
	h, mux := monitoredLookup()
	s := NewNative(&http.Server{Handler: h}, mux)
	s.native.Close()
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		c := &parallelReplay{pb: pb}
		ctx, cancel := context.WithCancel(b.Context())
		s.serveConn(ctx, &connection{Conn: c, cancel: cancel})
		if c.bad || c.replies != c.requests {
			b.Errorf("invalid replay: %d of %d responses", c.replies, c.requests)
		}
	})
}

func TestNativeBareDispatch(t *testing.T) {
	mux := http.NewServeMux()
	var saved *http.Request
	calls := 0
	for _, pattern := range []string{"/items/{id}", "/list"} {
		route := respond.NewLookup(pattern, func(ctx context.Context, id string) (string, error) {
			calls++
			if id == "fail" {
				return "", io.ErrUnexpectedEOF
			}
			return id, nil
		}, func(w http.ResponseWriter, r *http.Request, err error) {
			saved = r
			w.WriteHeader(422)
		})
		mux.Handle(route.Pattern, route)
	}
	wrapper := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) })
	other := http.NewServeMux()
	other.Handle("GET /items/{id}", wrapper)
	f := fallback{routes: mux}
	scopes := newRequestScopes(t.Context())
	for _, test := range []struct {
		handler http.Handler
		line    string
		status  int
		direct  bool
	}{
		{mux, "GET /items/fail", 422, true},
		{wrapper, "GET /items/42", 403, false},
		{other, "GET /items/42", 403, false},
		{mux, "GET /items/73", 200, true},
		{mux, "HEAD /list", 200, true},
	} {
		p := requestStream{reader: bufio.NewReader(strings.NewReader(test.line + " HTTP/1.1\r\n" + publicHeaders)), scopes: scopes}
		r, _, err := f.lookup(&p, requestMatch{}, 0)
		if err != nil || r == nil {
			t.Fatal(test.line, err)
		}
		w := new(response)
		if direct := p.scopes.serve(test.handler, w, r); direct != test.direct || w.status != test.status || p.scopes.input.Match.Route != nil || p.scopes.input.Match.Mux != nil {
			t.Fatalf("%s: direct %v, status %d", test.line, direct, w.status)
		}
		if test.direct {
			p.headers.release(r)
		}
		scopes = p.scopes
	}
	if calls != 3 || saved == nil || saved.Pattern != "GET /items/{id}" || saved.PathValue("id") != "fail" || saved.URL.Path != "/items/fail" || saved.Context().Err() != context.Canceled {
		t.Fatalf("callbacks %d, error request %v", calls, saved)
	}
}

func TestNativeLiteralStorage(t *testing.T) {
	_, mux := monitoredLookup()
	route := respond.NewLookup("/catalog", func(context.Context, string) (string, error) { return "ok", nil }, nil)
	mux.Handle(route.Pattern, route)
	targets := []string{"/catalog", "/catalog", "/catalog?token=private", "/items/42", "/catalog?", "/catalog"}
	var wire strings.Builder
	for _, target := range targets {
		wire.WriteString("GET " + target + " HTTP/1.1\r\n" + publicHeaders)
	}
	p := requestStream{reader: bufio.NewReader(strings.NewReader(wire.String())), scopes: newRequestScopes(t.Context())}
	f := fallback{routes: mux}
	for _, target := range targets {
		m, n, err := p.headers.peek(p.reader)
		if err != nil {
			t.Fatal(err)
		}
		r, _, err := f.lookup(&p, m, n)
		if err != nil || r == nil || r.RequestURI != target || r.URL.RequestURI() != target || p.headers.literal != "/catalog" {
			t.Fatalf("incorrect target or retained path for %q: %v %q", target, err, p.headers.literal)
		}
		match := p.scopes.input.Match
		if target == "/items/42" {
			if match.Route == route || match.Value != "42" {
				t.Fatal("stale literal match")
			}
		} else if match.Route != route || match.Value != "" {
			t.Fatal("stale wildcard value")
		}
		w := new(response)
		if !p.scopes.serve(mux, w, r) || w.status != 200 || p.scopes.input.Match != (respond.LookupMatch{}) {
			t.Fatal("invalid dispatch")
		}
		p.headers.release(r)
		if r.RequestURI != "" || r.URL.String() != "" {
			t.Fatal("reusable request retained a target")
		}
	}
}

// Each operation opens a fresh simulated connection. Include setup and
// shutdown, verify alternating IDs and report bytes per connection.
func BenchmarkNativeBurst(b *testing.B) {
	for _, requests := range []int{1, 4, 5, 32, 128} {
		b.Run(strconv.Itoa(requests), func(b *testing.B) {
			h, mux := monitoredLookup()
			s := NewNative(&http.Server{Handler: h}, mux)
			s.native.Close()
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					replayServer(b, s, requests)
				}
			})
		})
	}
}
