//go:build shanraq_perf && shanraq_index_control

package readhttp

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"shanraq.com/config"
	"shanraq.com/internal/respond"
	"shanraq.com/observe"
)

func indexedFixture(t testing.TB) *Server {
	t.Helper()
	type item struct {
		ID string `json:"id"`
	}
	var routes []respond.Lookup
	for _, path := range []string{"/items/{id}", "/items", "/items/new", "/other/{name}", "/"} {
		r := respond.NewLookup(path, func(_ context.Context, id string) (item, error) { return item{id}, nil }, nil)
		r.Bounded = true
		routes = append(routes, *r)
	}
	cfg := config.HTTP{PublicNativeHTTP: true, Addr: "127.0.0.1:0", AllowedHosts: []string{"example.test"}}
	std := &http.Server{ReadTimeout: time.Second, ReadHeaderTimeout: time.Second, WriteTimeout: time.Second, IdleTimeout: time.Second, MaxHeaderBytes: 64 << 10}
	s, err := NewBenchmarkIndexed(std, cfg, observe.New(observe.Options{}), routes)
	if err != nil {
		t.Fatal(err)
	}
	routes[0].Bounded = false
	if s.native.closed == nil {
		t.Fatal("missing index")
	}
	s.native.Close()
	return s
}

func TestIndexedSelection(t *testing.T) {
	s := indexedFixture(t)
	for _, method := range []string{"GET", "HEAD", "POST"} {
		for _, path := range []string{"/", "/items", "/items/new", "/items/42?x=1", "/other/name", "/items/", "/items/a/b", "/items/..", "/items/.", "//items/42", "/items/%2f", "/unknown"} {
			wire := method + " " + path + " HTTP/1.1\r\n" + publicHeaders
			p := requestStream{reader: bufio.NewReader(strings.NewReader(wire))}
			r, n, err := s.native.lookup(&p, requestMatch{}, 0)
			if err != nil {
				t.Fatal(err)
			}
			req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(wire)))
			if err != nil {
				t.Fatal(err)
			}
			want := (respond.LookupMux{ServeMux: s.native.routes}).Match(req)
			if got := p.scopes.input.Match; got != want || (r != nil) != (want.Route != nil) {
				t.Fatalf("%s %s got %+v want %+v", method, path, got, want)
			}
			if r == nil {
				if data, err := io.ReadAll(p.reader); err != nil || string(data) != wire || n != 0 {
					t.Fatal("changed handoff")
				}
			} else if n != len(wire) {
				t.Fatal("wrong byte count")
			}
		}
	}
	replayServer(t, s, 128)
}

func BenchmarkIndexedDispatch(b *testing.B) {
	for _, name := range []string{"ServeMux", "Index"} {
		b.Run(name, func(b *testing.B) {
			s := indexedFixture(b)
			if name == "ServeMux" {
				s.native.closed = nil
			}
			b.ReportAllocs()
			b.ResetTimer()
			replayServer(b, s, b.N)
		})
	}
}

func TestIndexedRefresh(t *testing.T) {
	const get = "GET /items/42 HTTP/1.1\r\n"
	const host = "Host: example.test\r\n"
	const initial = get + host + "User-Agent: a\r\n\r\n"
	const next = get + host + "User-Agent: b\r\n\r\n"
	s := indexedFixture(t)
	for _, reject := range []string{
		get + host + "Cookie: a=b\r\n\r\n",
		get + host + "Authorization: test\r\n\r\n",
		get + host + "Content-Length: 0\r\n\r\n",
		get + host + "User-Agent: b\r\nUser-Agent: c\r\n\r\n",
		get + "Host: other.test\r\n\r\n",
		get + host + "User-Agent: ",
		"POST /items/42 HTTP/1.1\r\n" + host + "\r\n",
		"GET /unknown HTTP/1.1\r\n" + host + "\r\n",
		initial,
	} {
		p := requestStream{reader: bufio.NewReader(strings.NewReader(initial))}
		check := func(wire, agent string) {
			t.Helper()
			p.reader.Reset(strings.NewReader(wire))
			m, n, err := p.headers.peek(p.reader)
			if err != nil {
				t.Fatal(err)
			}
			r, n, err := s.native.lookup(&p, m, n)
			if err != nil {
				t.Fatal(err)
			}
			if agent == "" {
				got, err := io.ReadAll(p.reader)
				if r != nil || n != 0 || string(got) != wire || err != nil {
					t.Fatalf("handoff lost bytes: %q", wire)
				}
				return
			}
			if r == nil || n != len(wire) || r.Header.Get("User-Agent") != agent {
				t.Fatalf("wrong request for %q", wire)
			}
			p.headers.release(r)
		}
		check(initial, "a")
		if reject == initial {
			check(next, "b")
			check(next, "b")
		}
		check(reject, "")
	}
}

// Use the same owned targets on both sides, including query stripping.
// Compare the complete match result, independent of encoding or sockets.
func BenchmarkIndexedMatch(b *testing.B) {
	for _, name := range []string{"ServeMux", "Index"} {
		b.Run(name, func(b *testing.B) {
			s := indexedFixture(b)
			if name == "ServeMux" {
				s.native.closed = nil
			}
			var requests [2]*http.Request
			for i, id := range []string{"42", "73"} {
				r, err := http.ReadRequest(bufio.NewReader(strings.NewReader("GET /items/" + id + "?view=short HTTP/1.1\r\n" + publicHeaders)))
				if err != nil {
					b.Fatal(err)
				}
				requests[i] = r
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				m := s.native.matchNative(requests[i&1])
				if m.Route == nil || m.Mux != s.native.routes || m.Value != [2]string{"42", "73"}[i&1] {
					b.Fatal("wrong route")
				}
			}
		})
	}
}
