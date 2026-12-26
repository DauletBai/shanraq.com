package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"net"
	"testing"

	shnrq "shanraq.com"
	"shanraq.com/internal/benchhtml"
)

var catalogClients = flag.Int("catalog-clients", 8, "number of concurrent TCP clients")

func catalogPage() ShopPage {
	p := shopPage()
	stock := p.Products
	p.Products = nil
	for i := range 24 {
		item := stock[i%len(stock)]
		item.Name += fmt.Sprintf(" <%d>", i+1)
		p.Products = append(p.Products, item)
	}
	return p
}

func BenchmarkCatalog(b *testing.B)    { catalogBenchmark(b, false) }
func BenchmarkCatalogTCP(b *testing.B) { catalogBenchmark(b, true) }

func catalogBenchmark(b *testing.B, network bool) {
	p := catalogPage()
	want := p.Reply()
	if want.Status != 200 || len(want.Body) != 2980 {
		b.Fatal("unexpected catalog")
	}
	for _, reuse := range []bool{false, true} {
		name := "Owned"
		if reuse {
			name = "Reuse"
		}
		b.Run(name, func(b *testing.B) {
			if network {
				handle := func(ctx context.Context, in shnrq.Input) shnrq.Reply {
					if reuse {
						return p.ReplyInto(in.HTMLBuffer())
					}
					return p.Reply()
				}
				routes := []shnrq.Endpoint{{Method: "GET", Path: "/", Handle: handle}}
				s, err := shnrq.New(shnrq.Config{Host: "web.test", AllowAnonymous: true, BrowserReads: true, MaxRequests: 1000}, routes)
				if err != nil {
					b.Fatal(err)
				}
				ln, err := net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					b.Fatal(err)
				}
				defer ln.Close()
				go s.Serve(ln)
				defer s.Close()
				benchhtml.RunClients(b, ln, want.Body, *catalogClients)
				return
			}
			var dst []byte
			if reuse {
				dst = make([]byte, 0, 4096)
			}
			b.ReportAllocs()
			for b.Loop() {
				var r shnrq.Reply
				if reuse {
					r = p.ReplyInto(dst)
				} else {
					r = p.Reply()
				}
				if r.Status != 200 || !bytes.Equal(want.Body, r.Body) {
					b.Fatal("wrong response")
				}
			}
		})
	}
}

func TestPageBuffers(t *testing.T) {
	clock := ClockPage{Time: "11:00", Title: "<Time> & tea"}
	shop := catalogPage()
	for _, p := range []interface {
		Reply() shnrq.Reply
		Live() shnrq.Reply
		ReplyInto([]byte) shnrq.Reply
		LiveInto([]byte) shnrq.Reply
	}{clock, shop} {
		for _, tc := range []struct {
			owned  shnrq.Reply
			render func([]byte) shnrq.Reply
		}{
			{p.Reply(), p.ReplyInto}, {p.Live(), p.LiveInto},
		} {
			original := bytes.Clone(tc.owned.Body)
			for _, n := range []int{0, 1, len(tc.owned.Body), 16384} {
				buf := bytes.Repeat([]byte("x"), n)
				got := tc.render(buf)
				if got.Status != 200 || !bytes.Equal(got.Body, tc.owned.Body) || cap(got.Body) != len(got.Body) {
					t.Fatalf("%T wrong output for capacity %d", p, n)
				}
				if n >= len(got.Body) && &got.Body[0] != &buf[0] {
					t.Fatal("failed to use caller buffer")
				}
				clear(buf)
				if !bytes.Equal(tc.owned.Body, original) {
					t.Fatal("owned body changed")
				}
			}
		}
	}
}

func TestPageAllocations(t *testing.T) {
	p := catalogPage()
	dst := make([]byte, 4096)
	var r shnrq.Reply
	count := testing.AllocsPerRun(1000, func() { r = p.ReplyInto(dst) })
	if count != 0 || r.Status != 200 || !bytes.Equal(r.Body, p.Reply().Body) {
		t.Fatal("reused page", count, r.Status)
	}
	if count = testing.AllocsPerRun(1000, func() { r = p.Reply() }); count > 1 {
		t.Fatal("owned page", count)
	}
}

// BenchmarkCatalogText isolates generated escaping and live binding costs.
// All variants reuse a buffer large enough for the complete result.
func BenchmarkCatalogText(b *testing.B) {
	for _, tc := range []struct{ name, text string }{
		{"ASCII", "Single origin tea"},
		{"Kazakh", "Шай мен бал"},
		{"Russian", "Чай с мятой"},
		{"Escaped", "Tea <milk> & 'honey'"},
	} {
		page := catalogPage()
		for i := range page.Products {
			page.Products[i].Name = tc.text
		}
		for _, live := range []bool{false, true} {
			mode := "Plain"
			render := page.ReplyInto
			if live {
				mode, render = "Live", page.LiveInto
			}
			b.Run(tc.name+"/"+mode, func(b *testing.B) {
				want := render(nil)
				if want.Status != 200 {
					b.Fatal("invalid catalog")
				}
				dst := make([]byte, 0, len(want.Body))
				b.ReportAllocs()
				for b.Loop() {
					got := render(dst)
					if got.Status != 200 || !bytes.Equal(got.Body, want.Body) {
						b.Fatal("render mismatch")
					}
				}
			})
		}
	}
}
