package readhttp

import (
	"io"
	"net/http"
	"strconv"
	"testing"

	"shanraq.com/internal/webpolicy"
)

// Isolate response framing from the client and kernel in the TCP benchmark.
func BenchmarkPolicyHeaders(b *testing.B) {
	w := response{header: make(http.Header)}
	webpolicy.Apply(w.header)
	w.header.Set("X-Request-Id", "ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	w.header.Set("Content-Type", "application/json")
	b.ReportAllocs()
	for b.Loop() {
		w.status = 0
		w.wire.Reset()
		w.WriteHeader(200)
	}
	if w.failed || w.wire.Len() == 0 {
		b.Fatal("invalid response")
	}
}

// Measure the complete publication of a small typed response, with the
// same request ID width and policy fields as the monitored transport.
func BenchmarkResponseDelivery(b *testing.B) {
	for _, size := range []int{11, 232, 4096} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			data := make([]byte, size)
			var w response
			b.ReportAllocs()
			for b.Loop() {
				w.policy = webpolicy.BufferedHeaders{Media: "application/json", RequestID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ"}
				w.WriteHeader(200)
				if n, err := w.Write(data); n != size || err != nil || !w.send(io.Discard, false) {
					b.Fatal("failed delivery")
				}
				w.reset()
			}
		})
	}
}
