package auth

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"shanraq.com/internal/jettest"
	"shanraq.com/jethttp/web"
)

func TestBrowserSessionOnOneConnection(t *testing.T) {
	_, routes, _ := securitySetup(t)
	srv, err := web.New([]string{"example.test"}, 32<<10, routes.Compile())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.Serve(ln) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		select {
		case <-done:
		case <-ctx.Done():
			t.Error("server did not stop")
		}
	}()
	c, err := net.DialTimeout("tcp4", ln.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(c)
	exchange := func(method, path, body, cookie string, status int) string {
		t.Helper()
		extra := ""
		if cookie != "" {
			extra = "Cookie: " + cookie + "\r\n"
		}
		if _, err := fmt.Fprintf(c, "%s /auth/%s HTTP/1.1\r\nHost: example.test\r\nOrigin: https://example.test\r\nX-Shanraq-Request: 1\r\nContent-Type: application/json\r\n%sContent-Length: %d\r\n\r\n%s", method, path, extra, len(body), body); err != nil {
			t.Fatal(err)
		}
		result, _ := jettest.Read(t, reader, method, status)
		if result.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("response could be cached")
		}
		pair, _, _ := strings.Cut(result.Header.Get("Set-Cookie"), ";")
		return pair
	}
	cookie := exchange("POST", "login", accountJSON, "", 204)
	if !strings.HasPrefix(cookie, cookieName+"=") {
		t.Fatal("missing cookie")
	}
	exchange("GET", "me", "", cookie, 200)
	exchange("GET", "me", "", "", 401)
	exchange("POST", "logout", "", cookie, 204)
	exchange("GET", "me", "", cookie, 401)
	exchange("POST", "forgot", `{"username":"unknown"}`, "", 202)
}

func TestBrowserWriteOrigin(t *testing.T) {
	for _, origin := range []string{"", "http://example.test", "https://other.test", "null", "https://example.test/"} {
		r := sessionRequest(t, "POST", "https://example.test/auth/logout", nil)
		r.Header.Set("X-Shanraq-Request", "1")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := web.NewResponse("test")
		new(Sessions).guard(func(*web.Response, *web.Request) { t.Fatal("unexpected dispatch") })(w, r)
		if w.Code != 403 {
			t.Errorf("origin %q returned %d", origin, w.Code)
		}
	}
}
