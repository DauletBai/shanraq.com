package readhttp

import (
	"net/http"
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
