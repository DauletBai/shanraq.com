// Run with go run ./examples/reactive and open http://127.0.0.1:18087.
package main

import (
	"context"
	"embed"
	"log"
	"net"
	"time"

	shnrq "shanraq.com"
	"shanraq.com/jettmpl"
	"shanraq.com/view"
)

//go:generate go run ../../cmd/shnrq html clock
//go:generate go run ../../cmd/shnrq html shop

//go:embed jet.js shop.css
var scripts embed.FS

func main() {
	const host = "127.0.0.1:18087"
	routes := []shnrq.Endpoint{{Method: "GET", Path: "/", Handle: func(_ context.Context, in shnrq.Input) shnrq.Reply {
		return ClockPage{Title: "Shanraq clock", Time: time.Now().UTC().Format("15:04:05 UTC")}.LiveInto(in.HTMLBuffer())
	}}, {Method: "GET", Path: "/shop", Handle: func(_ context.Context, in shnrq.Input) shnrq.Reply {
		return shopPage().LiveInto(in.HTMLBuffer())
	}}}
	for _, files := range []embed.FS{jettmpl.Client, scripts} {
		endpoints, err := view.Static(files)
		if err != nil {
			log.Fatal(err)
		}
		routes = append(routes, endpoints...)
	}
	s, err := shnrq.New(shnrq.Config{Host: host, AllowAnonymous: true, BrowserReads: true}, routes)
	if err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp4", host)
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(s.Serve(ln))
}
