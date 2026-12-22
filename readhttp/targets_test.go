package readhttp

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"shanraq.com/internal/respond"
	"shanraq.com/observe"
)

// Vary the working set without changing the wire length or response size.
// Preparing all requests up front excludes generation from the measurement.
type targetCase struct {
	path, id, wire string
	body           []byte
}

func targetSet(n int, query bool) []targetCase {
	cases := make([]targetCase, n)
	for i := range cases {
		id := strconv.Itoa(100000 + i)
		path := "/items/" + id
		target := path
		if query {
			target += "?page=" + id
		}
		cases[i] = targetCase{
			path: path,
			id:   id,
			wire: "GET " + target + " HTTP/1.1\r\n" + publicHeaders,
			body: []byte("\r\n\r\n" + `{"id":"` + id + `"}`),
		}
	}
	return cases
}

type targetConn struct {
	replayConn
	cases []targetCase
}

func (c *targetConn) Read(p []byte) (int, error) {
	if c.left == 0 {
		return 0, io.EOF
	}
	c.left--
	return copy(p, c.cases[c.replies%len(c.cases)].wire), nil
}

func (c *targetConn) Write(p []byte) (int, error) {
	want := c.cases[c.replies%len(c.cases)].body
	if !bytes.HasPrefix(p, []byte("HTTP/1.1 200 OK\r\n")) || !bytes.HasSuffix(p, want) {
		c.bad = true
	}
	c.replies++
	return len(p), nil
}

func targetServer(fn func(context.Context, string)) *Server {
	type item struct {
		ID string `json:"id"`
	}
	route := respond.NewLookup("/items/{id}", func(ctx context.Context, id string) (item, error) {
		if fn != nil {
			fn(ctx, id)
		}
		return item{id}, nil
	}, nil)
	route.Bounded = true
	h, mux := monitorRoute(route)
	s := NewMixed(&http.Server{Handler: h}, mux)
	s.native.Close() // Any fallback must fail the reply count.
	return s
}

func replayTargets(t testing.TB, s *Server, cases []targetCase, count int) {
	wire := &targetConn{replayConn: replayConn{left: count}, cases: cases}
	ctx, cancel := context.WithCancel(t.Context())
	s.serveConn(ctx, &connection{Conn: wire, cancel: cancel})
	if wire.bad || wire.left != 0 || wire.replies != count {
		t.Fatalf("invalid target replay: %d of %d responses", wire.replies, count)
	}
}

func TestNativeTargetOwnership(t *testing.T) {
	// A handler may keep the decoded argument and context after dispatch.
	// Reuse the reader, close the connection, then reuse the server's pool.
	const n = 1024
	var ids []string
	var contexts []context.Context
	s := targetServer(func(ctx context.Context, id string) {
		ids = append(ids, id)
		contexts = append(contexts, ctx)
	})
	cases := targetSet(n, false)
	replayTargets(t, s, cases, n)
	replayTargets(t, s, targetSet(n, true), n)
	if len(ids) != 2*n {
		t.Fatalf("got %d callbacks", len(ids))
	}
	seen := make(map[string]bool)
	for i, ctx := range contexts {
		key := observe.RequestID(ctx)
		if ids[i] != cases[i%n].id || ctx.Err() != context.Canceled || key == "" || seen[key] {
			t.Fatalf("lost request ownership or identity at %d (%s)", i, cases[i%n].path)
		}
		seen[key] = true
	}
}

var targetProfiles = []struct {
	name  string
	n     int
	query bool
}{
	{"Pair", 2, false},
	{"Catalog", 256, false},
	{"Wide", 4096, false},
	{"Query", 256, true},
}

func BenchmarkNativeTargets(b *testing.B) {
	for _, tc := range targetProfiles {
		b.Run(tc.name, func(b *testing.B) {
			cases := targetSet(tc.n, tc.query)
			s := targetServer(nil)
			b.ReportAllocs()
			b.ResetTimer()
			replayTargets(b, s, cases, b.N)
		})
	}
}

// The response contains only the final path segment. A retained substring
// can nevertheless keep all the query bytes alive after connection close.
func longQueryTargets() []targetCase {
	cases := targetSet(256, true)
	padding := "&q=" + strings.Repeat("x", 1536)
	for i := range cases {
		cases[i].wire = strings.Replace(cases[i].wire, " HTTP/", padding+" HTTP/", 1)
	}
	return cases
}

func BenchmarkNativeRetention(b *testing.B) {
	cases := longQueryTargets()
	for _, mode := range []string{"Transient", "Keep", "Clone"} {
		b.Run(mode, func(b *testing.B) {
			// Bound memory even if the benchmark runs for several minutes.
			kept := make([]string, 8192)
			at := 0
			s := targetServer(func(_ context.Context, id string) {
				if mode == "Transient" {
					return
				}
				if mode == "Clone" {
					id = strings.Clone(id)
				}
				kept[at] = id
				at = (at + 1) % len(kept)
			})
			b.ReportAllocs()
			b.ResetTimer()
			replayTargets(b, s, cases, b.N)
			b.StopTimer()
			if mode != "Transient" {
				for i, id := range kept[:min(len(kept), b.N)] {
					if id != cases[i%len(cases)].id {
						b.Fatalf("unexpected retained ID at %d", i)
					}
				}
			}
		})
	}
}
