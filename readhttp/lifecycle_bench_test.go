package readhttp

import (
	"context"
	"net/http"
	"testing"

	"shanraq.com/internal/respond"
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
	wire := &replayConn{left: count}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{Handler: h}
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
