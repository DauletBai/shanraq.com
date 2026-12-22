//go:build shanraq_perf

package jetbench

import (
	"context"
	"testing"

	"shanraq.com/internal/jethttp"
	"shanraq.com/internal/respond"
	"shanraq.com/observe"
)

func TestApplication(t *testing.T) {
	calls := 0
	var retained context.Context
	route := respond.NewLookup("/items/{id}", func(ctx context.Context, id string) (string, error) {
		calls++
		retained = ctx
		if ctx.Err() != nil || observe.RequestID(ctx) == "" {
			t.Error("missing request identity")
		}
		_ = ctx.Done()
		if id == "panic" {
			panic("test")
		}
		return id, nil
	}, nil)
	m := observe.New(observe.Options{})
	if _, err := New([]respond.Lookup{*route}, "example.test", m); err == nil {
		t.Fatal("unbounded")
	}
	route.Bounded = true
	srv, err := New([]respond.Lookup{*route}, "example.test", m)
	if err != nil {
		t.Fatal(err)
	}
	handle := srv.NewHandler(context.Background())
	last := ""
	for _, tc := range []struct {
		path, host string
		status     int
		want       string
	}{
		{"/items/a", "wrong.test", 421, `{"error":"invalid_host"}`},
		{"/missing", "example.test", 404, `{"error":"not_found"}`},
		{"/items/42", "EXAMPLE.TEST", 200, `"42"`},
		{"/items/another", "example.test", 200, `"another"`},
		{"/items/panic", "example.test", 500, `{"error":"internal_error"}`},
		{"/items/73", "example.test", 200, `"73"`},
	} {
		res := handle(jethttp.Request{Path: []byte(tc.path), Host: []byte(tc.host)})
		if res.Status != tc.status || string(res.Body) != tc.want || len(res.ID) != 26 || res.ID == last {
			t.Fatal(tc, res)
		}
		if retained != nil && (retained.Err() != context.Canceled || observe.RequestID(retained) != res.ID) {
			t.Fatal("scope leaked or identity changed")
		}
		last = res.ID
	}
	if got := m.Snapshot(); calls != 4 || got.Requests != 6 || got.InFlight != 0 || got.Panics != 1 {
		t.Fatal(calls, got)
	}
}

// The string callback may keep the value. Exercise changing IDs as well as
// the fixed one used on the wire. None of these callbacks observes Done.
func BenchmarkDispatch(b *testing.B) {
	for _, tc := range []struct{ name, a, b string }{
		{"list", "/items", "/items"},
		{"fixed", "/items/42", "/items/42"},
		{"changing", "/items/42", "/items/73"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var routes []respond.Lookup
			for _, pattern := range []string{"/items", "/items/{id}"} {
				r := respond.NewLookup(pattern, func(ctx context.Context, id string) (int, error) {
					if observe.RequestID(ctx) == "" || ctx.Err() != nil {
						b.Fatal("invalid scope")
					}
					return len(id), nil
				}, nil)
				r.Bounded = true
				routes = append(routes, *r)
			}
			srv, err := New(routes, "example.test", observe.New(observe.Options{}))
			if err != nil {
				b.Fatal(err)
			}
			handle := srv.NewHandler(context.Background())
			paths := [2][]byte{[]byte(tc.a), []byte(tc.b)}
			req := jethttp.Request{Host: []byte("example.test")}
			i := 0
			b.ReportAllocs()
			for b.Loop() {
				req.Path = paths[i]
				i ^= 1
				if reply := handle(req); reply.Status != 200 {
					b.Fatal(reply.Status)
				}
			}
		})
	}
}
