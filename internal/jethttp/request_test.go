package jethttp

import (
	"bufio"
	"bytes"
	"net/http"
	"strings"
	"testing"
)

const example = "GET /items/42?view=short HTTP/1.1\r\nHost: EXAMPLE.test\r\nUser-Agent: test\r\n\r\n"

func TestEndMatchesFirstDelimiter(t *testing.T) {
	// Enumerate all short alignments and overlaps, including split reads,
	// with an ordinary byte representing every non-CR/LF character.
	check := func(buf []byte) {
		t.Helper()
		want := 0
		if i := bytes.Index(buf[:min(len(buf), MaxHeader)], []byte("\r\n\r\n")); i >= 0 {
			want = i + 4
		} else if len(buf) >= MaxHeader {
			want = -1
		}
		for split := 0; split <= min(len(buf), MaxHeader-1); split++ {
			if want > 0 && split >= want {
				break
			}
			if got := End(buf, split); got != want {
				t.Fatalf("split=%d len=%d end=%d want=%d", split, len(buf), got, want)
			}
		}
	}
	var buf [9]byte
	for code := range 19683 { // 3^9
		for i := range buf {
			buf[i] = "x\r\n"[code%3]
			code /= 3
		}
		check(buf[:])
	}
	for n := MaxHeader - 5; n <= MaxHeader; n++ {
		check(append(bytes.Repeat([]byte{'x'}, n), "\r\n\r\n"...))
	}
}

func TestParse(t *testing.T) {
	for _, wire := range []string{example, "HEAD / HTTP/1.1\r\nAccept: */*\r\nHost: example.test\r\nAccept-Encoding: gzip\r\nAccept-Language: en\r\n\r\n"} {
		buf := []byte(wire + example)
		for i := 0; i < len(wire); i++ {
			if End(buf[:i], 0) != 0 || End(buf, i) != len(wire) {
				t.Fatalf("split at %d", i)
			}
			if _, ok := Parse(buf[:i]); ok {
				t.Fatalf("incomplete at %d", i)
			}
		}
		req, ok := Parse(buf[:len(wire)])
		ref, err := http.ReadRequest(bufio.NewReader(strings.NewReader(wire)))
		if !ok || err != nil || string(req.Path) != ref.URL.Path || string(req.Host) != ref.Host || req.Head != (ref.Method == "HEAD") || !req.Allows("example.test") || req.Allows("other.test") {
			t.Fatalf("request %q", wire)
		}
		if _, ok := Parse(buf); ok {
			t.Fatal("parsed two requests as one")
		}
	}
	prefix := "GET / HTTP/1.1\r\nHost: example.test\r\nUser-Agent: "
	for _, n := range []int{MaxHeader, MaxHeader + 1} {
		buf := []byte(prefix + strings.Repeat("x", n-len(prefix)-4) + "\r\n\r\n")
		_, ok := Parse(buf)
		if ok != (n == MaxHeader) || End(buf, 0) != map[int]int{MaxHeader: n, MaxHeader + 1: -1}[n] {
			t.Fatal(n)
		}
	}
}

func TestReject(t *testing.T) {
	const line = "GET / HTTP/1.1\r\n"
	const host = "Host: example.test\r\n"
	bad := []string{line + "\r\n", line + "Host: \r\n\r\n", line + "Host: a..b\r\n\r\n", line + "Host: a@b\r\n\r\n", "GET / HTTP/1.0\r\n" + host + "\r\n", "POST / HTTP/1.1\r\n" + host + "\r\n"}
	for _, field := range []string{"Host: a", "host: b", "Transfer-Encoding: chunked", "Content-Length: 0", "Upgrade: x", "Authorization: x", "Cookie: a=b", "Expect: 100-continue", "Connection: close", "Accept: a\r\nAccept: b", "User-Agent: a\n", " User-Agent: x", "Accept: a\x00", "Accept: a "} {
		bad = append(bad, line+host+field+"\r\n\r\n")
	}
	for _, path := range []string{"", "*", "//foo", "/a/", "/a/./b", "/..", "/%2F", "/a#b", "/a?b#c", "http://example.test/", "/a?\tb"} {
		bad = append(bad, "GET "+path+" HTTP/1.1\r\n"+host+"\r\n")
	}
	for _, wire := range bad {
		if _, ok := Parse([]byte(wire)); ok {
			t.Errorf("accepted %q", wire)
		}
	}
}

func TestRouter(t *testing.T) {
	routes := []Route[int]{{"/", 1}, {"/items/{id}", 2}, {"/items/new", 3}, {"/v1/items/{other}", 4}}
	router, ok := Compile(routes)
	if !ok {
		t.Fatal("compile")
	}
	routes[1].Handler = 22
	for _, tc := range []struct {
		path  string
		h     int
		value string
	}{{"/", 1, ""}, {"/items/42", 2, "42"}, {"/items/new", 3, ""}, {"/v1/items/a", 4, "a"}, {"/items/42/more", 0, ""}, {"/other", 0, ""}} {
		buf := []byte(tc.path)
		got, v, ok := router.Match(Request{Path: buf})
		clear(buf)
		if got != tc.h || v != tc.value || ok != (tc.h != 0) {
			t.Fatal(tc.path, got, v)
		}
	}
	for _, bad := range []string{"", "a", "/{1}", "/items/{}", "/{a}/b", "/../{x}", "/a//{id}", "/items/{other}", "/items/new"} {
		if _, ok := Compile(append(routes, Route[int]{bad, 5})); ok {
			t.Fatal(bad)
		}
	}
}

// Force a real escape for the ownership comparison. A local comparison
// alone lets the compiler keep short strings on the stack.
var retainedParameter string

func BenchmarkParse(b *testing.B) {
	wire := []byte(example)
	router, _ := Compile([]Route[int]{{"/items/{id}", 1}})
	b.Run("JetHTTP", func(b *testing.B) {
		for b.Loop() {
			n := End(wire, 0)
			req, ok := Parse(wire[:n])
			if !ok || !req.Allows("example.test") {
				b.Fatal("invalid")
			}
		}
	})
	b.Run("JetHTTPWithBorrowedRoute", func(b *testing.B) {
		for b.Loop() {
			req, ok := Parse(wire[:End(wire, 0)])
			h, v, match := router.MatchBytes(req)
			if !ok || !req.Allows("example.test") || !match || h != 1 || string(v) != "42" {
				b.Fatal("invalid")
			}
		}
	})
	b.Run("JetHTTPWithRoute", func(b *testing.B) {
		for b.Loop() {
			req, ok := Parse(wire[:End(wire, 0)])
			h, v, match := router.Match(req)
			if !ok || !req.Allows("example.test") || !match || h != 1 || v != "42" {
				b.Fatal("invalid")
			}
		}
	})
	b.Run("JetHTTPRetainedRoute", func(b *testing.B) {
		for b.Loop() {
			req, ok := Parse(wire[:End(wire, 0)])
			h, v, match := router.Match(req)
			if !ok || !req.Allows("example.test") || !match || h != 1 || v != "42" {
				b.Fatal("invalid")
			}
			retainedParameter = v
		}
	})
	b.Run("StandardReadRequest", func(b *testing.B) {
		src := bytes.NewReader(wire)
		br := bufio.NewReader(src)
		for b.Loop() {
			src.Reset(wire)
			br.Reset(src)
			req, err := http.ReadRequest(br)
			if err != nil || !strings.EqualFold(req.Host, "example.test") {
				b.Fatal("invalid")
			}
		}
	})
}

func TestSupportedRoutesAgreeWithServeMux(t *testing.T) {
	routes := []Route[string]{{"/", "/"}, {"/items", "/items"}, {"/items/{id}", "/items/{id}"}, {"/items/new", "/items/new"}, {"/v1/record/{id}", "/v1/record/{id}"}}
	router, ok := Compile(routes)
	if !ok {
		t.Fatal("compile")
	}
	mux := http.NewServeMux()
	for _, r := range routes {
		pattern := r.Pattern
		if pattern == "/" {
			pattern = "/{$}"
		}
		mux.Handle("GET "+pattern, http.NotFoundHandler())
	}
	for _, method := range []string{"GET", "HEAD"} {
		for _, target := range []string{"/", "/items", "/items/new", "/items/42?view=short", "/items/a-b_2.~", "/v1/record/3", "/other", "/items/more/parts"} {
			wire := method + " " + target + " HTTP/1.1\r\nHost: example.test\r\n\r\n"
			req, ok := Parse([]byte(wire))
			if !ok {
				t.Fatal(target)
			}
			ref, err := http.ReadRequest(bufio.NewReader(strings.NewReader(wire)))
			if err != nil {
				t.Fatal(err)
			}
			_, pattern := mux.Handler(ref)
			chosen, _, found := router.Match(req)
			if chosen == "/" {
				chosen = "/{$}"
			}
			if found != (pattern != "") || found && pattern != "GET "+chosen {
				t.Fatal(method, target, pattern, chosen)
			}
		}
	}
}

func TestParserAllocationBudget(t *testing.T) {
	wire := []byte(example)
	if n := testing.AllocsPerRun(1000, func() {
		req, ok := Parse(wire[:End(wire, 0)])
		if !ok || !req.Allows("example.test") {
			t.Fatal("parse")
		}
	}); n != 0 {
		t.Fatalf("parser allocated %g times", n)
	}
}

func TestBorrowedRouting(t *testing.T) {
	routes := []Route[int]{{"/items", 1}, {"/items/new", 2}, {"/items/{id}", 3}, {"/more/{name}", 4}}
	for _, n := range []int{1, 3, 4} {
		r, ok := Compile(routes[:n])
		if !ok {
			t.Fatal(n)
		}
		for _, path := range []string{"/items", "/items/new", "/items/42", "/items/" + strings.Repeat("x", 512), "/items/more/parts", "/more/a", "/"} {
			req := Request{Path: append([]byte(path), "suffix"...)[:len(path)]}
			handler, value, found := r.Match(req)
			if n == 3 && (path == "/items/more/parts" && found || path == "/items/new" && handler != 2 || path == "/items/42" && handler != 3) {
				t.Fatal(path)
			}
			if allocs := testing.AllocsPerRun(1000, func() {
				h, v, hit := r.MatchBytes(req)
				if h != handler || hit != found || string(v) != value || cap(v) != len(v) {
					t.Fatal(path, h, hit)
				}
			}); allocs != 0 {
				t.Fatal(path, allocs)
			}
			clear(req.Path)
			if value != "" && !strings.HasSuffix(path, value) {
				t.Fatal("aliased retained value")
			}
		}
	}
}

func TestAPIProfile(t *testing.T) {
	const host = " HTTP/1.1\r\nHost: example.test\r\n"
	const media = "Content-Type: application/json\r\n"
	for _, m := range []string{"POST", "PUT", "PATCH"} {
		for _, size := range []string{"1", "65536"} {
			head := []byte(m + " /items/42" + host + media + "Content-Length: " + size + "\r\n\r\n")
			if _, ok := Parse(head); ok {
				t.Fatal("read profile accepted mutation")
			}
			if allocs := testing.AllocsPerRun(1000, func() {
				req, method, n, ok := ParseAPI(head)
				if !ok || method != m || string(req.Path) != "/items/42" || n != 1 && n != MaxBody {
					t.Fatal(method, n)
				}
			}); allocs != 0 {
				t.Fatal(m, allocs)
			}
		}
	}
	const length = "Content-Length: 2\r\n"
	for _, bad := range []string{"", "0", "-1", "+2", "2x", "02", "65537", "2147483648", "2,2"} {
		if _, _, _, ok := ParseAPI([]byte("POST /" + host + media + "Content-Length: " + bad + "\r\n\r\n")); ok {
			t.Fatal(bad)
		}
	}
	for _, bad := range []string{length, media, media + media + length, length + length + media, media + length + "Transfer-Encoding: chunked\r\n", "Content-Type: text/plain\r\n" + length} {
		if _, _, _, ok := ParseAPI([]byte("POST /" + host + bad + "\r\n")); ok {
			t.Fatal(bad)
		}
	}
	for _, m := range []string{"GET", "HEAD", "DELETE", "CONNECT", "OPTIONS"} {
		if _, _, _, ok := ParseAPI([]byte(m + " /" + host + media + length + "\r\n")); ok {
			t.Fatal(m)
		}
	}
}

func TestBackendFields(t *testing.T) {
	buf := []byte("GET /books/42?q=go HTTP/1.1\r\nhost: example.test:80\r\nauthorization: Bearer sample\r\nConnection: close\r\n\r\n")
	var f Fields
	if n := testing.AllocsPerRun(1000, func() {
		r, method, size, ok := ParseBackend(buf, &f)
		if !ok || !r.Allows("example.test:80") || method != "GET" || size != 0 ||
			string(f.Query) != "q=go" || string(f.Authorization) != "Bearer sample" || !f.Close {
			t.Fatal("backend parse failed")
		}
	}); n != 0 {
		t.Fatalf("backend header allocated %v times", n)
	}
	if _, _, _, ok := ParseBackend([]byte("GET / HTTP/1.1\r\nHost: example.test\r\n\r\n"), &f); !ok ||
		f.Authorization != nil || f.Close || f.Query != nil {
		t.Error("fields leaked across requests")
	}
}
