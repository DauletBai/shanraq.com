package tcp

import (
	"context"
	"testing"
	"time"

	"shanraq.com/internal/jethttp"
)

// Exercise a real cancelable connection parent, ID propagation and both
// framing policies. No sockets or application storage in this measurement.
func BenchmarkAPIDispatch(b *testing.B) {
	parent, stop := context.WithCancel(context.Background())
	defer stop()
	for _, method := range []string{"GET", "PATCH", "DELETE"} {
		b.Run(method, func(b *testing.B) {
			data := []byte(`{"count":3}`)
			var body []byte
			if method == "PATCH" {
				body = data
			}
			handle := func(ctx context.Context, in Input) Reply {
				if RequestID(ctx) != in.ID || ctx.Err() != nil || string(in.Param) != "42" {
					b.Fatal("scope")
				}
				if method == "DELETE" {
					return Reply{Status: 204}
				}
				return Reply{Status: 200, Body: data}
			}
			s, err := NewPollingAPI("example.test", time.Second, []Endpoint{{method, "/items/{id}", handle}})
			if err != nil {
				b.Fatal(err)
			}
			req := jethttp.Request{Path: []byte("/items/42"), Host: []byte("example.test")}
			b.ReportAllocs()
			for b.Loop() {
				r, _ := s.api.dispatch(parent, req, method, body)
				if r.Status != 200 && r.Status != 204 {
					b.Fatal(r.Status)
				}
			}
		})
	}
}
