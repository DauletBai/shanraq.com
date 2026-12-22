package readhttp

import (
	"io"
	"net/http"
	"strconv"
	"testing"

	"shanraq.com/internal/respond"
	"shanraq.com/internal/webpolicy"
	"shanraq.com/observe"
	"shanraq.com/security"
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

// Measure the complete publication of a typed response, with the
// same request ID width and policy fields as the monitored transport.
func BenchmarkResponseDelivery(b *testing.B) {
	for _, size := range []int{11, 232, smallLimit, localBodyLimit, 16384, vectorThreshold - 1, vectorThreshold} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			data := make([]byte, size)
			w := response{cache: new(bodyCache)}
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

// A closing connection cannot reuse a second body buffer on a later request.
func BenchmarkResponseClose(b *testing.B) {
	for _, size := range []int{232, smallLimit, 16384} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			data := make([]byte, size)
			cache := new(bodyCache)
			b.ReportAllocs()
			for b.Loop() {
				w := response{cache: cache}
				if !w.WriteBuffered(200, "application/json", data) || w.send(io.Discard, true) {
					b.Fatal("unexpected keep-alive")
				}
			}
		})
	}
}

// Include the monitor so both the admission of typed output and the
// initial buffer size follow the public listener's normal response path.
func BenchmarkFirstPolicyFrame(b *testing.B) {
	for _, size := range []int{11, 232, 4096} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			body := make([]byte, size)
			h := observe.New(observe.Options{}).HTTP(security.Protect(http.HandlerFunc(func(out http.ResponseWriter, _ *http.Request) {
				respond.Write(out, 200, "application/json", body)
			})))
			scopes := newRequestScopes(b.Context())
			req, _ := http.NewRequest("GET", "http://example.test/list", nil)
			b.ReportAllocs()
			for b.Loop() {
				w := new(response)
				scopes.serve(h, w, req)
				if w.framed == 0 || w.length != size || !w.send(io.Discard, false) {
					b.Fatal("invalid frame")
				}
			}
		})
	}
}
