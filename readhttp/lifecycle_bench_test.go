package readhttp

import (
	"context"
	"net/http"
	"testing"

	"shanraq.com/internal/respond"
	"shanraq.com/observe"
	"shanraq.com/security"
)

func replayHandler(observe func(context.Context)) http.Handler {
	type item struct {
		ID string `json:"id"`
	}
	mux := http.NewServeMux()
	mux.Handle("GET /items/{id}", respond.JSON(200, func(r *http.Request) (item, error) {
		if observe != nil {
			observe(r.Context())
		}
		return item{r.PathValue("id")}, nil
	}, nil))
	return mux
}

func replay(t testing.TB, h http.Handler, count int) {
	replayServer(t, &Server{Handler: h}, count)
}

func replayServer(t testing.TB, s *Server, count int) {
	wire := &replayConn{left: count}
	ctx, cancel := context.WithCancel(context.Background())
	s.serveConn(ctx, &connection{Conn: wire, cancel: cancel})
	if wire.bad || wire.replies != count {
		t.Fatalf("invalid replay: %d of %d responses", wire.replies, count)
	}
}

func BenchmarkRequestLifecycle(b *testing.B) {
	for _, tc := range []struct {
		name    string
		observe func(context.Context)
	}{
		{"JSON", nil},
		{"Err", func(c context.Context) {
			if c.Err() != nil {
				panic("early cancellation")
			}
		}},
		{"Done", func(c context.Context) {
			select {
			case <-c.Done():
				panic("early cancellation")
			default:
			}
		}},
		{"Child", func(c context.Context) { _, cancel := context.WithCancel(c); cancel() }},
	} {
		b.Run(tc.name, func(b *testing.B) {
			h := replayHandler(tc.observe)
			b.ReportAllocs()
			b.ResetTimer()
			replay(b, h, b.N)
		})
	}
}

func replayPublic() *PublicMux {
	type item struct {
		ID string `json:"id"`
	}
	m := new(PublicMux)
	GetJSON(m, "/items/{id}", func(_ context.Context, id string) (item, error) {
		return item{id}, nil
	})
	return m
}

func BenchmarkPublicLifecycle(b *testing.B) {
	m := replayPublic()
	b.ReportAllocs()
	b.ResetTimer()
	replay(b, m, b.N)
}

// Exercise the same typed lookup, host check and monitor as shanraq.Handler.
// The wire alternates IDs so a cached response cannot satisfy this benchmark.
func monitoredLookup() (http.Handler, *http.ServeMux) {
	type item struct {
		ID string `json:"id"`
	}
	route := respond.NewLookup("/items/{id}", func(_ context.Context, id string) (item, error) {
		return item{id}, nil
	}, nil)
	return monitorRoute(route)
}

func monitorRoute(route *respond.Lookup) (http.Handler, *http.ServeMux) {
	mux := http.NewServeMux()
	mux.Handle(route.Pattern, route)
	var index respond.LookupIndex
	index.Add(route)
	policy := security.Policy{AllowedHosts: []string{"example.test"}}
	return observe.New(observe.Options{}).HTTP(policy.Wrap(respond.LookupMux{ServeMux: mux, Index: &index})), mux
}

func BenchmarkMonitoredLookupLifecycle(b *testing.B) {
	h, _ := monitoredLookup()
	b.ReportAllocs()
	b.ResetTimer()
	replay(b, h, b.N)
}

func BenchmarkNativeLookupLifecycle(b *testing.B) {
	h, mux := monitoredLookup()
	s := NewNative(&http.Server{Handler: h}, mux)
	s.native.Close() // A transfer during replay must fail the reply count.
	b.ReportAllocs()
	b.ResetTimer()
	replayServer(b, s, b.N)
}
