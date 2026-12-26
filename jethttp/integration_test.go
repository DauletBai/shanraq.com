package jethttp_test

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/url"
	template "shanraq.com/jettmpl/layout"
	"strings"
	"testing"
	"time"

	"shanraq.com/jethttp"
	"shanraq.com/resource"
)

func TestStoreAdapter(t *testing.T) {
	// An existing resource.Memory can be reused without copying the records.
	db := resource.NewMemory(func(_ int64, s string) string { return s })
	a := jethttp.CRUD(db, func(in jethttp.Input) (string, jethttp.Reply) {
		if len(in.Body) == 0 {
			return "", jethttp.JSON(422, "empty")
		}
		return string(in.Body), jethttp.Reply{}
	})
	ctx := t.Context()
	check := func(got jethttp.Reply, status int, want string) {
		t.Helper()
		if got.Status != status || want != "" && string(got.Body) != want {
			t.Fatalf("got %d %s, want %d %s", got.Status, got.Body, status, want)
		}
	}
	item := jethttp.Input{Param: []byte("1")}
	check(a.Create(ctx, item), 422, "")
	check(a.Create(ctx, jethttp.Input{Body: []byte("one")}), 201, `"one"`)
	check(a.Get(ctx, item), 200, `"one"`)
	check(a.Replace(ctx, item), 422, "")
	item.Body = []byte("two")
	check(a.Replace(ctx, item), 200, `"two"`)
	check(a.List(ctx, jethttp.Input{Query: url.Values{"limit": {"1"}, "after": {"0"}}}), 200, `["two"]`)
	for _, query := range []string{"limit=101", "limit=0", "after=-1", "after=00", "after=1&after=2", "abc=1"} {
		q, _ := url.ParseQuery(query)
		in := jethttp.Input{Query: q, Param: []byte("1"), Body: []byte("x")}
		want := `{"error":"invalid_query"}`
		if q.Has("limit") {
			want = `{"error":"invalid_limit"}`
		}
		check(a.List(ctx, in), 400, want)
		check(a.Delete(ctx, in), 400, `{"error":"invalid_item"}`)
		check(a.Create(ctx, in), 400, `{"error":"invalid_query"}`)
	}
	for _, id := range []string{"0", "-1", "01", "+1", "9223372036854775808"} {
		check(a.Get(ctx, jethttp.Input{Param: []byte(id)}), 400, "")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	check(a.Get(canceled, item), 503, "")
	check(a.Delete(ctx, item), 204, "")
	check(a.Delete(ctx, item), 404, `{"error":"not_found"}`)
	check(a.Get(ctx, item), 404, `{"error":"not_found"}`)
}

func TestHTMLOnWire(t *testing.T) {
	page := template.Must(template.New("book").Parse("<h1>{{.}}</h1>"))
	_, addr, _ := start(t, jethttp.Config{AllowAnonymous: true}, func(_ context.Context, in jethttp.Input) jethttp.Reply {
		if string(in.Param) == "99" {
			return jethttp.HTML(page, strings.Repeat("X", 65536))
		}
		return jethttp.HTML(page, "<script>")
	})
	c := dial(t, addr)
	br := bufio.NewReader(c)
	write(t, c, get)
	r, b := read(t, br, "GET", 200)
	if b != "<h1>&lt;script&gt;</h1>" || r.Header.Get("Content-Type") != "text/html; charset=utf-8" || !strings.Contains(r.Header.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatal(b, r.Header)
	}
	write(t, c, strings.Replace(get, "GET", "HEAD", 1))
	h, b := read(t, br, "HEAD", 200)
	if b != "" || h.ContentLength != r.ContentLength {
		t.Fatal(h, b)
	}
	for _, req := range []string{strings.Replace(get, "42", "99", 1), "POST /books HTTP/1.1\r\nHost: example.test\r\nContent-Length: 2\r\nContent-Type: application/json\r\n\r\n{}"} {
		c := dial(t, addr)
		write(t, c, req)
		resp, body := read(t, bufio.NewReader(c), strings.Fields(req)[0], 500)
		if resp.Header.Get("Content-Type") != "application/json" || strings.Contains(body, "<h1>") {
			t.Fatal(resp, body)
		}
	}
}

func TestRunDrain(t *testing.T) {
	for _, timeout := range []time.Duration{time.Second, 10 * time.Millisecond} {
		t.Run(timeout.String(), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			entered, release, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
			s, err := jethttp.New(jethttp.Config{Host: host, AllowAnonymous: true}, jethttp.Resource{Get: func(c context.Context, _ jethttp.Input) jethttp.Reply {
				close(entered)
				select {
				case <-release:
				case <-c.Done():
					close(stopped)
				}
				return jethttp.JSON(200, "ok")
			}}.Routes("/books"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- s.Run(ctx, ln, timeout) }()
			c := dial(t, ln.Addr().String())
			write(t, c, get)
			wait(t, entered)
			cancel()
			if timeout == time.Second {
				close(release)
				read(t, bufio.NewReader(c), "GET", 200)
				if err := wait(t, done); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := wait(t, done); !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal(err)
				}
				wait(t, stopped)
			}
		})
	}
}
