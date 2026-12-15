package readhttp

import (
	"bufio"
	"bytes"
	"net/http"
	"reflect"
	"testing"

	"shanraq.com/internal/webpolicy"
)

func TestPolicyHeaders(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(http.Header)
		fast   bool
	}{
		{"JSON", func(http.Header) {}, true},
		{"HTML", func(h http.Header) { h.Set("Content-Type", "text/html; charset=utf-8") }, true},
		{"extra", func(h http.Header) { h.Add("Set-Cookie", "a=b") }, false},
		{"policy", func(h http.Header) { h.Set("Content-Security-Policy", "default-src 'none'") }, false},
		{"missing", func(h http.Header) { h.Del("X-Frame-Options"); h.Set("X-Test", "ok") }, false},
		{"duplicate", func(h http.Header) { h.Add("Referrer-Policy", "origin") }, false},
		{"newline", func(h http.Header) { h.Set("X-Request-Id", "ID\r\nX-Test: invalid") }, false},
		{"multiple", func(h http.Header) { h.Add("X-Request-Id", "OTHER") }, false},
		{"media", func(h http.Header) { h.Set("Content-Type", "text/plain") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := response{header: make(http.Header)}
			webpolicy.Apply(w.header)
			w.header.Set("Content-Type", "application/json")
			w.header.Set("X-Request-Id", "ABC123")
			tc.change(w.header)
			if w.writePolicyHeaders() != tc.fast {
				t.Fatal("unexpected serialization path")
			}
			w.wire.Reset()
			var standard bytes.Buffer
			standard.WriteString("HTTP/1.1 200 OK\r\n")
			w.header.Write(&standard)
			w.WriteHeader(200)
			parse := func(b *bytes.Buffer) http.Header {
				b.WriteString("\r\n")
				r, err := http.ReadResponse(bufio.NewReader(b), nil)
				if err != nil {
					t.Fatal(err)
				}
				r.Body.Close()
				r.Header.Del("Date")
				return r.Header
			}
			if got, want := parse(&w.wire), parse(&standard); !reflect.DeepEqual(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		})
	}
}
