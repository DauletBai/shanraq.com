package view_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	shnrq "shanraq.com"
	"shanraq.com/internal/jettest"
	"shanraq.com/jettmpl"
	"shanraq.com/view"
)

func TestCatalogBuffer(t *testing.T) {
	for _, n := range []int{0, 24, 128, 480} {
		page, data, ref := catalogFixture(t, n)
		want := ref(t.Context(), shnrq.Input{})
		dst := make([]byte, len(want.Body))
		var got shnrq.Reply
		if allocs := testing.AllocsPerRun(100, func() { got = page.ReplyInto(dst, data) }); allocs != 0 {
			t.Fatalf("%d rows: %.1f allocations with exact buffer", n, allocs)
		}
		if got.Status != 200 || !bytes.Equal(got.Body, want.Body) || cap(got.Body) != len(got.Body) || &got.Body[0] != &dst[0] {
			t.Fatalf("%d rows: expected complete borrowed page", n)
		}
		before := bytes.Clone(dst)
		// A detached input has no connection. Only the owned body may
		// allocate, including when the request carries a non-empty ID.
		input := shnrq.Input{Method: "GET", ID: "detached"}
		if allocs := testing.AllocsPerRun(100, func() { got = page.ReplyFor(input, data) }); allocs > 1 {
			t.Fatalf("%d rows: %.1f allocations for detached reply", n, allocs)
		}
		if got.Status != 200 || !bytes.Equal(got.Body, before) {
			t.Fatal("detached reply changed")
		}
		small := dst[: len(dst)-1 : len(dst)-1]
		got = page.ReplyInto(small, data)
		if got.Status != 200 || !bytes.Equal(got.Body, before) || &got.Body[0] == &dst[0] {
			t.Fatal("undersized destination did not yield an owned reply")
		}
		data.Title = "invalid\xff"
		if got = page.ReplyInto(dst, data); got.Status != 500 || !bytes.Equal(before, dst) || bytes.Contains(got.Body, []byte("invalid")) {
			t.Fatal("render error changed destination or exposed data")
		}
	}
}

func TestNativeBufferPipeline(t *testing.T) {
	page, err := jettmpl.CompileHTML[book]("<p>{{.Name}}</p>")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{
		"a": "one", "b": "two", "full": strings.Repeat("x", 4089),
		"over":    strings.Repeat("x", 4085) + "&", // 4097 bytes after escaping
		"max":     strings.Repeat("y", (64<<10)-7),
		"claimed": strings.Repeat("z", 9000), "last": "four",
	}
	handle := view.NativeHandler(page, func(_ context.Context, in shnrq.Input) (book, error) {
		if string(in.Param) == "claimed" {
			dst := in.HTMLBuffer()
			if cap(dst) == 0 {
				t.Error("no scratch for loader")
			} else {
				dst[:1][0] = '!'
			}
		}
		return book{Name: names[string(in.Param)]}, nil
	})
	check := func(ctx context.Context, in shnrq.Input) shnrq.Reply {
		got := handle(ctx, in)
		if in.HTMLBuffer() != nil {
			t.Error("incorrect buffer claim", string(in.Param))
		}
		return got
	}
	srv, err := shnrq.New(shnrq.Config{Host: "web.test", AllowAnonymous: true, BrowserReads: true, BatchReads: true}, []shnrq.Endpoint{{Method: "GET", Path: "/books/{id}", Handle: check}})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go srv.Serve(ln)
	defer srv.Close()
	c, err := net.DialTimeout("tcp4", ln.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	cases := [][2]string{
		{"GET", "a"}, {"HEAD", "b"}, {"GET", "over"}, {"HEAD", "max"},
		{"GET", "max"}, {"GET", "claimed"}, {"GET", "full"}, {"GET", "over"}, {"GET", "last"},
	}
	var wire strings.Builder
	for _, tc := range cases {
		fmt.Fprintf(&wire, "%s /books/%s HTTP/1.1\r\nHost: web.test\r\n\r\n", tc[0], tc[1])
	}
	if _, err = io.WriteString(c, wire.String()); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(c)
	for _, tc := range cases {
		res, body := jettest.Read(t, r, tc[0], 200)
		want := "<p>" + strings.ReplaceAll(names[tc[1]], "&", "&amp;") + "</p>"
		if res.ContentLength != len(want) || (tc[0] == "GET" && body != want) {
			t.Fatal(tc, len(body), res.ContentLength)
		}
	}
}

func BenchmarkCatalogReply(b *testing.B) {
	for _, n := range []int{0, 24, 128} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			page, data, ref := catalogFixture(b, n)
			want := ref(b.Context(), shnrq.Input{})
			for _, name := range []string{"Owned", "Reuse"} {
				b.Run(name, func(b *testing.B) {
					var dst []byte
					if name == "Reuse" {
						dst = make([]byte, 0, len(want.Body))
					}
					b.ReportAllocs()
					for b.Loop() {
						got := page.ReplyInto(dst, data)
						if got.Status != 200 || !bytes.Equal(want.Body, got.Body) {
							b.Fatal("incorrect catalog")
						}
					}
				})
			}
		})
	}
}
