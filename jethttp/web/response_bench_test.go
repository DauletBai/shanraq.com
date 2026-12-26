package web

import (
	"io"
	"net"
	template "shanraq.com/jettmpl/layout"
	"strings"
	"testing"

	"shanraq.com/internal/benchhtml"
)

func benchmarkPage(b *testing.B, repeats int) (Handler, []byte) {
	b.Helper()
	const title = "Tea & coffee"
	body := strings.Repeat("<p>Local catalogue</p>", repeats)
	page := template.Must(template.New("page").Parse("<h1>{{.}}</h1>" + body))
	return DirectPage(page, "page", title), []byte("<h1>Tea &amp; coffee</h1>" + body)
}

// Measure construction and framing independently of the socket and client.
func BenchmarkWebsiteReply(b *testing.B)      { benchmarkWebsiteReply(b, 90) }
func BenchmarkWebsiteLargeReply(b *testing.B) { benchmarkWebsiteReply(b, 1450) }

func benchmarkWebsiteReply(b *testing.B, repeats int) {
	handle, body := benchmarkPage(b, repeats)
	r := new(Request)
	b.ReportAllocs()
	for b.Loop() {
		w := NewResponse("ABCDEFGHIJKLMNOPQRSTUVWXYZ")
		w.out = io.Discard
		handle(w, r)
		if err := w.send(); err != nil || w.BytesWritten() != int64(len(body)) {
			b.Fatal("incorrect response", err)
		}
	}
}

// BenchmarkWebsiteTCP includes client work. With -benchtime=65536x each of
// eight clients reconnects every 1,000 requests, the listener's keepalive cap.
func BenchmarkWebsiteTCP(b *testing.B)      { benchmarkWebsiteTCP(b, 90) }
func BenchmarkWebsiteLargeTCP(b *testing.B) { benchmarkWebsiteTCP(b, 1450) }

func benchmarkWebsiteTCP(b *testing.B, repeats int) {
	handle, body := benchmarkPage(b, repeats)
	srv, err := New([]string{"web.test"}, 0, handle)
	if err != nil {
		b.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	defer ln.Close()
	go srv.Serve(ln)
	defer srv.Close()
	benchhtml.Run(b, ln, body)
}

// Both variants serve the same immutable document with identical validators.
func BenchmarkStaticHTML(b *testing.B) {
	body := []byte(strings.Repeat("<p>Local catalogue</p>", 100))
	r := new(Request)
	for _, tc := range []struct {
		name   string
		handle Handler
	}{{"Buffered", Asset("text/html; charset=utf-8", body)}, {"Direct", DirectHTML(body)}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				w := NewResponse("ABCDEFGHIJKLMNOPQRSTUVWXYZ")
				w.out = io.Discard
				tc.handle(w, r)
				if err := w.send(); err != nil || w.BytesWritten() != int64(len(body)) {
					b.Fatal("incorrect response", err)
				}
			}
		})
	}
}
