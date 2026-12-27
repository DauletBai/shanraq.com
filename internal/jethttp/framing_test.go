package jethttp

import (
	"bytes"
	"reflect"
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

// Compare the precomputed Host shortcut with the general parser, including
// reuse of fields from a previous request on a persistent connection.
func FuzzHeaderParser(f *testing.F) {
	fast, ok := NewHeaderParser("example.test")
	if !ok {
		f.Fatal("invalid fixture")
	}
	for _, header := range []string{
		"GET / HTTP/1.1\r\nHost: example.test\r\n\r\n",
		"HEAD /a?q=x HTTP/1.1\r\nHost: example.test\r\nSec-Fetch-Mode: navigate\r\n\r\n",
		"GET / HTTP/1.1\r\nHost: example.test\r\nhost: example.test\r\n\r\n",
		"PATCH /a HTTP/1.1\r\nHost: example.test\r\nContent-Type: Application/JSON\r\nContent-Length: 8\r\n\r\n",
		"DELETE /item/1 HTTP/1.1\r\nhost: EXAMPLE.test\r\nConnection: Close\r\n\r\n",
	} {
		f.Add([]byte(header))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > MaxHeader+1 {
			return
		}
		used := Fields{Authorization: []byte("old"), Close: true, NoCache: true}
		for _, browser := range []bool{false, true} {
			var clean Fields
			r, m, n, ok := fast.Parse(b, &used, browser)
			ref, method, size, valid := (HeaderParser{}).Parse(b, &clean, browser)
			if ok != valid || ok && (m != method || n != size || !reflect.DeepEqual(r, ref) || !reflect.DeepEqual(used, clean)) {
				t.Fatal("optimized and general parsers disagree")
			}
			if !ok {
				continue
			}
			write := m == "PUT" || m == "PATCH" || m == "POST"
			if End(b, 0) != len(b) || !ValidAuthority(r.Host) || r.Head != (m == "HEAD") || n < 0 || n > MaxBody || (n > 0) != write {
				t.Fatal("request boundary, method or body size mismatch")
			}
			for _, field := range [][]byte{r.Path, r.Host, used.Query, used.Authorization, used.Agent, used.Accept, used.Language} {
				if cap(field) != len(field) {
					t.Fatal("field extends past its data")
				}
			}
		}
	})
}
