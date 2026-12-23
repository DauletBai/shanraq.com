package main

import (
	"context"
	"io"
	"net/url"
	"strconv"
	"strings"

	"shanraq.com/jethttp/web"
)

func benchmarkSite(ctx context.Context) web.Handler { return siteHandler(ctx, new(web.Routes), true) }
func testRequest(method, path string, body io.Reader) *web.Request {
	u, err := url.Parse(path)
	if err != nil {
		panic(err)
	}
	var b []byte
	if body != nil {
		b, err = io.ReadAll(body)
		if err != nil {
			panic(err)
		}
	}
	r := web.RequestForTest(context.Background(), method, u, b)
	if r.Host == "" {
		r.Host = "example.com"
	}
	r.RemoteAddr = "192.0.2.1:1234"
	return r
}
func addCookie(r *web.Request, c *cookie) { r.Header.Set("Cookie", c.Name+"="+c.Value) }
func cookies(w *web.Response) []*cookie {
	var out []*cookie
	for _, s := range w.Header().Values("Set-Cookie") {
		head, tail, _ := strings.Cut(s, "; ")
		name, value, _ := strings.Cut(head, "=")
		c := &cookie{Name: name, Value: value}
		for a := range strings.SplitSeq(tail, "; ") {
			k, v, _ := strings.Cut(a, "=")
			switch k {
			case "SameSite":
				c.SameSite = v
			case "Secure":
				c.Secure = true
			case "HttpOnly":
				c.HttpOnly = true
			case "Max-Age":
				c.MaxAge, _ = strconv.Atoi(v)
				if c.MaxAge == 0 {
					c.MaxAge = -1
				}
			}
		}
		out = append(out, c)
	}
	return out
}
