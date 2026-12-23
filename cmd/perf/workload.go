package main

import (
	"context"
	"net"

	shnrq "shanraq.com"
	"shanraq.com/jettmpl"
)

type item struct {
	ID string `json:"id"`
}

type activeCase struct {
	name, address string
	request       []byte
	media, want   string
}

// Only connect to the JetHTTP listener created by this process.
func start() ([]activeCase, func(), error) {
	page := jettmpl.MustCompile(`<h1>{{.Title}}</h1>`)
	server, err := shnrq.New(shnrq.Config{Host: "perf.test", AllowAnonymous: true}, []shnrq.Endpoint{
		{Method: "GET", Path: "/items/{id}", Handle: func(_ context.Context, in shnrq.Input) shnrq.Reply {
			return shnrq.JSON(200, item{ID: string(in.Param)})
		}},
		{Method: "POST", Path: "/items", Handle: func(_ context.Context, in shnrq.Input) shnrq.Reply {
			var v item
			if in.Decode(&v) != nil {
				return shnrq.JSON(400, "invalid")
			}
			return shnrq.JSON(200, v)
		}},
		{Method: "GET", Path: "/menu", Handle: func(context.Context, shnrq.Input) shnrq.Reply {
			return page.Reply("Tea & coffee")
		}},
	})
	if err != nil {
		return nil, nil, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, nil, err
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(ln) }()
	stop := func() { _ = ln.Close(); _ = server.Close(); <-done }
	addr := ln.Addr().String()
	const body = `{"id":"42"}`
	return []activeCase{
		{"JetHTTP/json", addr, []byte("GET /items/42 HTTP/1.1\r\nHost: perf.test\r\n\r\n"), "application/json", body},
		{"JetHTTP/decode", addr, []byte("POST /items HTTP/1.1\r\nHost: perf.test\r\nContent-Type: application/json\r\nContent-Length: 11\r\n\r\n" + body), "application/json", body},
		{"JetHTTP/jettmpl", addr, []byte("GET /menu HTTP/1.1\r\nHost: perf.test\r\nAccept: text/html\r\n\r\n"), "text/html", "<h1>Tea &amp; coffee</h1>"},
	}, stop, nil
}
