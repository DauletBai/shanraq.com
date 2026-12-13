package dev

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestPreview(t *testing.T) {
	v := revision{id: 7}
	for _, tc := range []struct {
		path, accept, kind string
		status             int
		modified           bool
	}{
		{"/", "text/html", "text/html; charset=utf-8", 200, true},
		{"/", "text/html", "text/html", 404, true},
		{"/", "text/html", "text/plain", 405, true},
		{"/", "text/html", "application/json", 500, true},
		{"/api/items", "text/html", "application/json", 500, false},
		{"/", "application/json", "application/json", 500, false},
		{"/", "text/html", "application/json", 200, false},
		{"/", "text/html", "text/html", 206, false},
	} {
		req := httptest.NewRequest("GET", tc.path, nil)
		req.Header.Set("Accept", tc.accept)
		const original = "original"
		res := &http.Response{Request: req, StatusCode: tc.status, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(original)), ContentLength: int64(len(original))}
		res.Header.Set("X-Request-ID", "<unsafe>")
		res.Header.Set("Content-Type", tc.kind)
		res.Header.Set("ETag", "tag")
		if err := v.modify(res); err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(res.Body)
		res.Body.Close()
		html := string(data)
		if err != nil || res.ContentLength != int64(len(data)) || strings.Contains(html, "<unsafe>") || res.StatusCode != tc.status {
			t.Fatal(tc, err)
		}
		if tc.modified {
			if !strings.Contains(html, `data-version="7"`) || res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("ETag") != "" {
				t.Fatal(tc, html)
			}
			if tc.status >= 400 && (strings.Contains(html, original) || !strings.Contains(html, "&lt;unsafe&gt;")) {
				t.Fatal("unsafe error page", html)
			}
		} else if html != original {
			t.Fatal(tc, html)
		}
	}
}

func TestWatchFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	start, err := snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"bin", "nested", "public", "vendor", "secrets"} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"bin/out.go", "nested/go.mod", "nested/main.go", "vendor/ignore.go", "secrets/key.txt", ".ignored.go", "site.log"} {
		if err := os.WriteFile(name, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := snapshot(); err != nil || !maps.Equal(start, got) {
		t.Fatal(got, err)
	}
	for _, name := range []string{"main.go", "go.mod", "public/photo.png", "home.html"} {
		if err := os.WriteFile(name, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := snapshot()
		if err != nil || got[name].size != 4 {
			t.Fatal(name, err)
		}
	}
}

func TestDevRefusesPublicListener(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	for _, addr := range []string{"0.0.0.0:8080", ":8080", "[::]:8080", "example.com:8080"} {
		if err := watch(t.Context(), ".", t.TempDir(), addr); err == nil || !strings.Contains(err.Error(), "loopback") {
			t.Fatal(addr, err)
		}
	}
	t.Setenv("APP_ENV", "production")
	t.Setenv("HTTP_ALLOWED_HOSTS", "localhost")
	if err := watch(t.Context(), ".", t.TempDir(), "127.0.0.1:0"); err == nil || !strings.Contains(err.Error(), "development") {
		t.Fatal(err)
	}
}

func TestSplitDiagnostic(t *testing.T) {
	var log strings.Builder
	var hint location
	w := lineWriter{dst: &log, match: hint.match}
	input := strings.Repeat("x", 6000) + "\npanic: pages/home.html: template: content:17: unclosed action\n"
	for _, b := range []byte(input) {
		if _, err := w.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	if hint != "views/pages/home.html:17" || log.String() != input {
		t.Fatal(hint)
	}
}
