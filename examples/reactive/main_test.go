package main

import (
	"bytes"
	"context"
	_ "embed"
	"net"
	template "shanraq.com/jettmpl/layout"
	"testing"

	shnrq "shanraq.com"
	"shanraq.com/internal/benchhtml"
)

//go:embed views/native/clock.html
var source string

// Both renderers must return the same complete page, including the trailing newline.
func BenchmarkClock(b *testing.B)    { benchmarkClock(b, false) }
func BenchmarkClockTCP(b *testing.B) { benchmarkClock(b, true) }
func benchmarkClock(b *testing.B, tcp bool) {
	ref := template.Must(template.New("clock").Parse(source))
	page := ClockPage{Title: "Tea & Coffee + <Go>", Time: "11:30:00 UTC"}
	want := shnrq.HTML(ref, page)
	if got := page.Reply(); got.Status != 200 || want.Status != 200 || !bytes.Equal(got.Body, want.Body) {
		b.Fatal("render mismatch")
	}
	for _, tc := range []struct {
		name   string
		render func() shnrq.Reply
	}{
		{"Standard", func() shnrq.Reply { return shnrq.HTML(ref, page) }},
		{"Typed", page.Reply},
	} {
		b.Run(tc.name, func(b *testing.B) {
			if tcp {
				routes := []shnrq.Endpoint{{Method: "GET", Path: "/", Handle: func(context.Context, shnrq.Input) shnrq.Reply { return tc.render() }}}
				srv, err := shnrq.New(shnrq.Config{Host: "web.test", AllowAnonymous: true, BrowserReads: true, MaxRequests: 1000}, routes)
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
				benchhtml.Run(b, ln, want.Body)
				return
			}
			b.ReportAllocs()
			for b.Loop() {
				r := tc.render()
				if r.Status != 200 || !bytes.Equal(r.Body, want.Body) {
					b.Fatal("render mismatch")
				}
			}
		})
	}
}

func TestGeneratedClock(t *testing.T) {
	page := ClockPage{Title: "Go & Rust", Time: "<12:00>"}
	ref := template.Must(template.New("clock").Parse(source))
	want := shnrq.HTML(ref, page)
	if got := page.Reply(); got.Status != 200 || want.Status != 200 || !bytes.Equal(got.Body, want.Body) {
		t.Fatal("regenerate the clock page")
	}
}
