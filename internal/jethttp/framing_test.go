package jethttp

import (
	"bytes"
	"testing"
)

func FuzzHeaderBoundary(f *testing.F) {
	for _, s := range []string{"", "GET / HTTP/1.1\r\nHost: localhost\r\n\r\nGET /next HTTP/1.1\r\n", "POST / HTTP/1.1\r\nHost: example.org\r\nContent-Length: 3\r\n\r\nabc", "\r\n\r", "\n\r\n\r\n"} {
		f.Add([]byte(s), uint16(len(s)/2))
	}
	f.Add(append(bytes.Repeat([]byte("x"), MaxHeader-4), []byte("\r\n\r\n")...), uint16(MaxHeader-1))
	f.Fuzz(func(t *testing.T, b []byte, split uint16) {
		n := bytes.Index(b[:min(len(b), MaxHeader)], []byte("\r\n\r\n"))
		want := 0
		if n >= 0 {
			want = n + 4
		} else if len(b) >= MaxHeader {
			want = -1
		}
		at := int(split) % (min(len(b), MaxHeader) + 1)
		got := End(b[:at], 0)
		if got == 0 {
			got = End(b, at)
		}
		if got != want || End(b, 0) != want {
			t.Fatalf("split %d got %d want %d", at, got, want)
		}
		if got <= 0 {
			return
		}
		for _, parse := range []func([]byte, *Fields) (Request, string, int, bool){ParseBackend, ParseWeb} {
			req, method, size, ok := parse(b[:got:got], new(Fields))
			if ok && (size < 0 || method == "" || len(req.Path) == 0) {
				t.Fatal("invalid parsed request")
			}
		}
	})
}
