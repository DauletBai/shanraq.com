package jethttp_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com/jethttp"
)

// Exercise the HTTP boundary using a TLS test frontend and a private
// HTTP/1.1 hop on loopback. net/http is a test dependency only.
func TestTLSProxy(t *testing.T) {
	var calls atomic.Int32
	cfg := jethttp.Config{Authenticate: func(_ context.Context, token string) (string, bool) {
		return "editor", token == "test"
	}}
	_, addr, _ := start(t, cfg, func(_ context.Context, in jethttp.Input) jethttp.Reply {
		calls.Add(1)
		var book struct {
			Title string `json:"title"`
		}
		if in.Subject != "editor" || in.Query.Get("lang") != "kk" ||
			in.Decode(&book) != nil || book.Title != "Go" {
			t.Error("unexpected request at backend")
		}
		return jethttp.JSON(201, book)
	})
	target := &url.URL{Scheme: "http", Host: addr}
	transport := &http.Transport{DisableCompression: true}
	defer transport.CloseIdleConnections()
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(target)
			p.Out.Host = host
			h := make(http.Header)
			for _, k := range []string{"Authorization", "Content-Type", "User-Agent"} {
				if v := p.Out.Header.Values(k); len(v) > 0 {
					h[k] = v
				}
			}
			p.Out.Header = h
		},
	}
	front := httptest.NewTLSServer(proxy)
	defer front.Close()
	client := front.Client()
	client.Timeout = 3 * time.Second
	for _, code := range []int{401, 201, 401} {
		r, err := http.NewRequest("POST", front.URL+"/books?lang=kk", strings.NewReader(`{"title":"Go"}`))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Forwarded-For", "192.0.2.1")
		r.Header.Set("X-Subject", "editor")
		if code == 201 {
			r.Header.Set("Authorization", "Bearer test")
		}
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != code || res.Header.Get("Cache-Control") != "no-store" ||
			res.Header.Get("X-Request-Id") == "" || code == 201 && string(body) != `{"title":"Go"}` {
			t.Fatalf("unexpected response %d %s %v", res.StatusCode, body, err)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("expected only one authenticated action, got %d", calls.Load())
	}
}
