package readhttp

import (
	"bufio"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const publicHeaders = "Host: example.test\r\nAccept: application/json\r\nUser-Agent: test\r\n\r\n"

func (h *headerBlock) read(br *bufio.Reader) (*http.Request, error) {
	m, size, err := h.peek(br)
	if err != nil {
		return nil, err
	}
	return h.consume(br, m, size)
}

func learned(t testing.TB) headerBlock {
	t.Helper()
	r, err := http.ReadRequest(bufio.NewReader(strings.NewReader("GET /old HTTP/1.1\r\n" + publicHeaders)))
	if err != nil {
		t.Fatal(err)
	}
	var h headerBlock
	h.learn(r)
	r.Header["Accept"][0] = "changed"
	if h.wire != publicHeaders {
		t.Fatal("missing canonical header block")
	}
	return h
}

func TestPublicHeaderIsolation(t *testing.T) {
	h := learned(t)
	br := bufio.NewReader(strings.NewReader("GET /a%2Fb?x=1 HTTP/1.1\r\n" + publicHeaders + "HEAD /next HTTP/1.1\r\n" + publicHeaders))
	first, err := h.read(br)
	if err != nil {
		t.Fatal(err)
	}
	if first.URL.Path != "/a/b" || first.URL.RawPath != "/a%2Fb" || first.URL.Query().Get("x") != "1" || first.Header.Get("Accept") != "application/json" {
		t.Fatal(first)
	}
	first.Header["Accept"][0] = "changed"
	first.Header.Set("X-Test", "private")
	first.SetPathValue("id", "previous")
	second, err := h.read(br)
	if err != nil {
		t.Fatal(err)
	}
	if second.URL.Path != "/next" || second.Method != "HEAD" || second.Header.Get("Accept") != "application/json" || second.Header.Get("X-Test") != "" || second.PathValue("id") != "" || first.URL.Path != "/a/b" {
		t.Fatal(second)
	}
}

func TestSpareRequestDropsTarget(t *testing.T) {
	h := learned(t)
	parse := func(target string) *http.Request {
		t.Helper()
		r, err := h.read(bufio.NewReader(strings.NewReader("GET " + target + " HTTP/1.1\r\n" + publicHeaders)))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, target := range []string{"/first?token=private", "/empty?"} {
		r := parse(target)
		h.release(r)
		if r.RequestURI != "" || r.URL.String() != "" {
			t.Fatal("idle connection kept a request target")
		}
		if escaped := parse("/a%2Fb"); escaped == r || escaped.URL.Path != "/a/b" {
			t.Fatal("escaped request skipped normal decoding")
		}
		next := parse("/next")
		if next != r || h.spare != nil || next.URL.String() != "/next" || next.RequestURI != "/next" {
			t.Fatal("unexpected target or ownership on reuse")
		}
	}
}

func TestSkipPrivateOrAmbiguousHeaders(t *testing.T) {
	for _, extra := range []string{"Cookie: id=123", "Authorization: Bearer test", "X-Tenant: test", "Accept: one\r\nAccept: two", "Connection: close", "Accept: " + strings.Repeat("x", 1025)} {
		var h headerBlock
		r, err := http.ReadRequest(bufio.NewReader(strings.NewReader("GET / HTTP/1.1\r\nHost: x\r\n" + extra + "\r\n\r\n")))
		if err != nil {
			t.Fatal(err)
		}
		h.learn(r)
		if h.wire != "" || h.n != 0 {
			t.Fatal("unexpected header retention")
		}
	}
}

func FuzzRequestParity(f *testing.F) {
	for _, line := range []string{"GET /a%2Fb?q=two HTTP/1.1", "HEAD /abc HTTP/1.1", "GET /? HTTP/1.1",
		"GET //a-b/~x.y_2?q=x? HTTP/1.1", "GET /x?%20 HTTP/1.1", "GET /x?x=\x7f HTTP/1.1",
		"GET /x?y=\x00 HTTP/1.1", "GET /a#b HTTP/1.1", "GET /a b HTTP/1.1", "GET /%zz HTTP/1.1", "GET /a\nHost: other HTTP/1.1", "GET / HTTP/1.0", "POST / HTTP/1.1", "GET /қала HTTP/1.1"} {
		f.Add(line, publicHeaders)
	}
	for _, extra := range []string{"Cookie: id=42", "Authorization: Bearer abc", "Content-Length: 3", "Transfer-Encoding: chunked", "Host: example.test", "X: " + strings.Repeat("x", 4096)} {
		f.Add("GET / HTTP/1.1", strings.TrimSuffix(publicHeaders, "\r\n")+extra+"\r\n\r\n")
	}
	h := learned(f)
	f.Fuzz(func(t *testing.T, line, headers string) {
		if len(line)+len(headers) > headerLimit {
			return
		}
		input := line + "\r\n" + headers + "GET /tail HTTP/1.1\r\n" + publicHeaders
		a, b := bufio.NewReader(strings.NewReader(input)), bufio.NewReader(strings.NewReader(input))
		got, err := h.read(a)
		want, refErr := http.ReadRequest(b)
		if refErr != nil {
			if err == nil || err == errUnsupported {
				t.Fatalf("read %v, standard %v", err, refErr)
			}
			return
		}
		if !allowed(want) {
			if err != errUnsupported {
				t.Fatalf("expected unsupported request, got %v", err)
			}
			return
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("got %#v, want %#v", got, want)
		}
		left, _ := io.ReadAll(a)
		right, _ := io.ReadAll(b)
		if string(left) != string(right) {
			t.Fatal("reader consumed different bytes")
		}
	})
}

func BenchmarkRequestHeaders(b *testing.B) {
	h := learned(b)
	for _, tc := range []struct {
		name, header string
		cached       bool
	}{
		{"Standard", publicHeaders, false}, {"Repeated", publicHeaders, true}, {"Changed", "Host: other\r\nCookie: id=1\r\n\r\n", true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var src strings.Reader
			br := bufio.NewReader(&src)
			inputs := [2]string{"GET /a HTTP/1.1\r\n" + tc.header, "GET /b HTTP/1.1\r\n" + tc.header}
			i := 0
			b.ReportAllocs()
			for b.Loop() {
				i ^= 1
				src.Reset(inputs[i])
				br.Reset(&src)
				var r *http.Request
				var err error
				if tc.cached {
					r, err = h.read(br)
				} else {
					r, err = http.ReadRequest(br)
					if err == nil && !allowed(r) {
						err = errUnsupported
					}
				}
				if err != nil || r == nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestScanBoundaries(t *testing.T) {
	h := learned(t)
	first := "HEAD /items/7? HTTP/1.1\r\n" + publicHeaders
	for i := 0; i < len(first); i++ {
		if _, n := h.scan([]byte(first[:i])); n != 0 {
			t.Fatalf("accepted prefix of length %d", i)
		}
	}
	for _, change := range []string{"Cookie: id=1", "Authorization: Bearer sample", "X-Test: changed", "Content-Length: 1", "Accept: text/html"} {
		wire := first[:len(first)-2] + change + "\r\n\r\n"
		if _, n := h.scan([]byte(wire)); n != 0 {
			t.Fatalf("accepted additional header %q", change)
		}
	}
	wire := []byte(first + "GET /next HTTP/1.1\r\n" + publicHeaders)
	m, n := h.scan(wire)
	if n != len(first) || m.method != "HEAD" || string(m.target) != "/items/7?" || m.pathEnd != len("/items/7") {
		t.Fatal("wrong request boundary")
	}
	req := h.request(m)
	clear(wire)
	if req.RequestURI != "/items/7?" || req.URL.Path != "/items/7" || !req.URL.ForceQuery {
		t.Fatal("request retained input buffer")
	}
}

func TestScanTargetBytes(t *testing.T) {
	h := learned(t)
	// Include controls after a query separator and after a character that
	// already requires net/url decoding. Neither may end validation early.
	for _, prefix := range []string{"/", "/x?", "/%2F"} {
		for c := range 256 {
			target := prefix + string([]byte{byte(c)}) + "z"
			input := "HEAD " + target + " HTTP/1.1\r\n" + publicHeaders
			m, n := h.scan([]byte(input))
			if c <= ' ' || c == 0x7f {
				if n != 0 {
					t.Fatalf("accepted control or space in %q", target)
				}
				continue
			}
			want, err := http.ReadRequest(bufio.NewReader(strings.NewReader(input)))
			if n != len(input) || string(m.target) != target {
				t.Fatalf("wrong boundary for %q", target)
			}
			got := h.request(m)
			if (err != nil && got != nil) || (err == nil && !reflect.DeepEqual(got, want)) {
				t.Fatalf("target %q differs from net/http: got %#v, want %#v (%v)", target, got, want, err)
			}
		}
	}
}

func TestRequestTargetParity(t *testing.T) {
	h := learned(t)
	for _, target := range []string{"/", "//other/path", "/~name/a_b-3.txt", "/x?", "/x??", "/x?q=?", "/x?a=b&c=+%20", "/x?a=%ZZ", "/x?y=#z", "/a%2Fb?x=1", "/қала", "/a;b", "/a#b", "/a+b", "/a:b"} {
		input := "GET " + target + " HTTP/1.1\r\n" + publicHeaders
		want, err := http.ReadRequest(bufio.NewReader(strings.NewReader(input)))
		if err != nil {
			t.Fatal(err)
		}
		m, n := h.scan([]byte(input))
		if n != len(input) {
			t.Fatalf("missed %q", target)
		}
		got := h.request(m)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: got %#v, want %#v", target, got, want)
		}
	}
}

func BenchmarkRequestTarget(b *testing.B) {
	h := learned(b)
	for _, tc := range []struct{ name, target, path string }{
		{"Simple", "/items/42", "/items/42"},
		{"Escaped", "/items/a%2Fb", "/items/a/b"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			wire := []byte("GET " + tc.target + " HTTP/1.1\r\n" + publicHeaders)
			m, n := h.scan(wire)
			if n != len(wire) {
				b.Fatal("missing request")
			}
			b.ReportAllocs()
			for b.Loop() {
				r := h.request(m)
				if r == nil || r.URL.Path != tc.path || r.UserAgent() != "test" {
					b.Fatal("incorrect request")
				}
			}
		})
	}
}

func BenchmarkScan(b *testing.B) {
	h := learned(b)
	wire := []byte("GET /items/42?page=2 HTTP/1.1\r\n" + publicHeaders)
	b.ReportAllocs()
	for b.Loop() {
		m, n := h.scan(wire)
		if n != len(wire) || m.pathEnd != len("/items/42") {
			b.Fatal("scan failed")
		}
	}
}

func TestAdmissionAfterPublicHeaders(t *testing.T) {
	for _, input := range []string{
		"GET / HTTP/1.1\r\nHost: invalid host\r\n\r\n",
		"GET / HTTP/1.0\r\n" + publicHeaders,
		"POST / HTTP/1.1\r\n" + publicHeaders,
		"GET / HTTP/1.1\r\nHost: example.test\r\nContent-Length: 1\r\n\r\nx",
	} {
		h := learned(t)
		if _, err := h.read(bufio.NewReader(strings.NewReader(input))); err != errUnsupported {
			t.Fatalf("expected unsupported request, got %v", err)
		}
		var empty headerBlock
		if _, err := empty.read(bufio.NewReader(strings.NewReader(input))); err != errUnsupported || empty.wire != "" {
			t.Fatalf("learned an unsupported request: %q, %v", empty.wire, err)
		}
	}
}

func TestOwnedHeaderSlots(t *testing.T) {
	fields := []string{"Accept: a\r\n", "Accept-Encoding: b\r\n", "Accept-Language: c\r\n", "User-Agent: d\r\n"}
	for n := 0; n <= len(fields); n++ {
		var h headerBlock
		wire := "GET /path HTTP/1.1\r\nHost: example.test\r\n" + strings.Join(fields[:n], "") + "\r\n"
		br := bufio.NewReader(strings.NewReader(strings.Repeat(wire, 3)))
		want, err := h.read(br)
		if err != nil {
			t.Fatal(err)
		}
		first, err := h.read(br)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range first.Header {
			if cap(v) != 1 {
				t.Fatal("exposed adjacent values")
			}
			v[0] = "modified"
		}
		first.URL.Path = "/changed"
		last, err := h.read(br)
		if err != nil || !reflect.DeepEqual(last, want) || len(last.Header) != n {
			t.Fatalf("header isolation with %d fields: %v", n, err)
		}
	}
}

func TestRequestHeaderStorage(t *testing.T) {
	fields := []string{"Accept: application/json", "Accept-Encoding: gzip", "Accept-Language: en", "User-Agent: test"}
	wire := "Host: test\r\n"
	for n := 0; n <= len(fields); n++ {
		if n > 0 {
			wire += fields[n-1] + "\r\n"
		}
		for _, target := range []string{"/items/1?sort=id", "/items/a%2Fb"} {
			raw := "GET " + target + " HTTP/1.1\r\n" + wire + "\r\n"
			var h headerBlock
			reader := bufio.NewReader(strings.NewReader(strings.Repeat(raw, 3)))
			want, err := h.read(reader)
			if err != nil || h.n != n || h.wire != wire+"\r\n" {
				t.Fatalf("learn %d: %v", n, err)
			}
			first, err := h.read(reader)
			if err != nil || !reflect.DeepEqual(first, want) {
				t.Fatalf("first %d: %v", n, err)
			}
			for key, values := range first.Header {
				if len(values) != 1 || cap(values) != 1 {
					t.Fatalf("shared header capacity for %s", key)
				}
				values[0] = "changed"
			}
			first.Header.Set("Private", "yes")
			first.URL.Path = "/changed"
			next, err := h.read(reader)
			if err != nil || !reflect.DeepEqual(next, want) || first.URL.Path != "/changed" {
				t.Fatalf("request alias at %d: %v", n, err)
			}
		}
	}
}
