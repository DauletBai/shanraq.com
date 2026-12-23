package view_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	shnrq "shanraq.com"
	"shanraq.com/view"
)

func TestApplication(t *testing.T) {
	pages, err := view.Parse(fstest.MapFS{
		"layouts/base.html":       {Data: []byte(`{{template "content" .}}`)},
		"pages/public/about.html": {Data: []byte("About")},
		"pages/book.html":         {Data: []byte("<h1>{{.}}</h1>")},
	}, "base", nil)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := pages.PublicPages()
	if err != nil || len(routes) != 1 {
		t.Fatal(routes, err)
	}
	routes = append(routes, shnrq.Endpoint{Method: "GET", Path: "/book", Handle: view.Handler(pages, "book", func(ctx context.Context, in shnrq.Input) (string, error) {
		if shnrq.RequestID(ctx) != in.ID || in.ID == "" {
			return "", fmt.Errorf("missing ID")
		}
		return "<Go>", nil
	})})
	assets, err := view.Static(fstest.MapFS{"app.css": {Data: []byte("body{}")}, "test.png": {Data: []byte{255, 1, 2}}})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	srv, err := shnrq.New(shnrq.Config{Host: "web.test", AllowAnonymous: true, BrowserReads: true, BatchReads: true}, append(routes, assets...))
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go srv.Serve(ln)
	c, err := net.DialTimeout("tcp4", ln.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	var requests strings.Builder
	cases := []struct {
		method, path, media, body string
		length                    int
	}{
		{"GET", "/book", "text/html", "<h1>&lt;Go&gt;</h1>", 19},
		{"HEAD", "/static/app.css", "text/css", "", 6},
		{"GET", "/static/app.css", "text/css", "body{}", 6},
		{"GET", "/static/test.png", "image/png", string([]byte{255, 1, 2}), 3},
		{"GET", "/about", "text/html", "About", 5},
	}
	for _, x := range cases {
		fmt.Fprintf(&requests, "%s %s HTTP/1.1\r\nHost: web.test\r\nSec-Fetch-Mode: navigate\r\nCache-Control: max-age=0\r\n\r\n", x.method, x.path)
	}
	if _, err = io.WriteString(c, requests.String()); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(c)
	for _, x := range cases {
		var head strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				t.Fatal(err, head.String())
			}
			if line == "\r\n" {
				break
			}
			head.WriteString(line)
		}
		for _, part := range []string{"HTTP/1.1 200", "Content-Type: " + x.media, fmt.Sprintf("Content-Length: %d\r\n", x.length), "X-Content-Type-Options: nosniff"} {
			if !strings.Contains(head.String(), part) {
				t.Fatal(x.path, part, head.String())
			}
		}
		b := make([]byte, len(x.body))
		if _, err := io.ReadFull(r, b); err != nil || string(b) != x.body {
			t.Fatal(x.path, err, string(b))
		}
	}
}

func TestRejectUnsafeAssets(t *testing.T) {
	for name, file := range map[string]*fstest.MapFile{
		"book.key": {}, ".env.js": {}, "link.css": {Mode: fs.ModeSymlink}, "huge.css": {Data: make([]byte, 65537)}, "bad.js": {Data: []byte{255}}, "a b.css": {},
	} {
		if _, err := view.Static(fstest.MapFS{name: file}); err == nil {
			t.Error(name)
		}
	}
}
