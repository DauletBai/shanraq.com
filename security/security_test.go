package security_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"shanraq.com"
	"shanraq.com/assets"
	"shanraq.com/cache"
	"shanraq.com/observe"
	"shanraq.com/security"
)

func checkHeaders(t *testing.T, h http.Header) {
	t.Helper()
	for key, want := range map[string]string{
		"X-Frame-Options":              "DENY",
		"X-Content-Type-Options":       "nosniff",
		"Referrer-Policy":              "no-referrer",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Permissions-Policy":           "camera=(), microphone=(), geolocation=()",
	} {
		if h.Get(key) != want {
			t.Errorf("%s: %q", key, h.Get(key))
		}
	}
	csp := h.Get("Content-Security-Policy")
	for _, rule := range []string{"default-src 'self'", "frame-ancestors 'none'", "object-src 'none'", "form-action 'self'", "base-uri 'none'"} {
		if !strings.Contains(csp, rule) {
			t.Errorf("missing %q: %s", rule, csp)
		}
	}
	if strings.Contains(csp, "unsafe") || h.Get("Access-Control-Allow-Origin") != "" {
		t.Error(h)
	}
}

func TestProtect(t *testing.T) {
	for _, tc := range []struct {
		method, site, origin string
		want                 int
	}{
		{"GET", "cross-site", "https://other.test", 204},
		{"POST", "", "", 204},
		{"POST", "same-origin", "https://app.test", 204},
		{"POST", "", "https://app.test", 204},
		{"DELETE", "", "https://other.test", 403},
		{"PUT", "same-site", "", 403},
		{"PATCH", "cross-site", "", 403},
		{"POST", "", "null", 403},
	} {
		r := httptest.NewRequest(tc.method, "https://app.test/", nil)
		if tc.site != "" {
			r.Header.Set("Sec-Fetch-Site", tc.site)
		}
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		called := false
		h := security.Protect(http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
			called = true
			if out != w || req != r {
				t.Error("handler lost the original request or writer")
			}
			out.WriteHeader(204)
		}))
		h.ServeHTTP(w, r)
		checkHeaders(t, w.Result().Header)
		if w.Code != tc.want || called != (tc.want == 204) {
			t.Fatalf("%+v: %d", tc, w.Code)
		}
		if w.Code == 403 && (w.Header().Get("Cache-Control") != "no-store" || w.Body.String() != `{"error":"forbidden"}`) {
			t.Error(w)
		}
	}
}

func TestPolicy(t *testing.T) {
	hosts := []string{"app.test:8443"}
	h := security.Policy{AllowedHosts: hosts, HSTSMaxAge: time.Hour}.Wrap(http.NotFoundHandler())
	hosts[0] = "other.test"
	for _, tc := range []struct {
		url  string
		code int
		hsts string
	}{
		{"https://APP.test:8443/", 404, "max-age=3600"},
		{"http://app.test:8443/", 404, ""},
		{"https://app.test/", 421, ""},
		{"https://other.test/", 421, ""},
	} {
		r := httptest.NewRequest("GET", tc.url, nil)
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Forwarded-Host", "app.test:8443")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		checkHeaders(t, w.Result().Header)
		if w.Code != tc.code || w.Header().Get("Strict-Transport-Security") != tc.hsts {
			t.Error(tc, w)
		}
	}
	for _, p := range []security.Policy{{AllowedHosts: []string{""}}, {AllowedHosts: []string{"*.test"}}, {HSTSMaxAge: -time.Second}, {HSTSMaxAge: time.Millisecond}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("accepted %+v", p)
				}
			}()
			p.Wrap(http.NotFoundHandler())
		}()
	}
}

func TestStatic(t *testing.T) {
	files := fstest.MapFS{
		"css/main.css": {Data: []byte("body{}")},
		"logo.svg":     {Data: []byte("<svg/>")},
		"css/.secret":  {Data: []byte("private")},
		".hidden/file": {Data: []byte("private")},
	}
	h := security.Protect(security.Static(files))
	for _, path := range []string{"/", "/css", "/css/", "/css/.secret", "/.hidden/file", "/css/../logo.svg", "/missing"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 || strings.Contains(w.Body.String(), "private") {
			t.Fatal(path, w)
		}
	}
	for _, method := range []string{"GET", "HEAD", "POST"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/css/main.css", nil)
		r.Header.Set("Range", "bytes=0-3")
		h.ServeHTTP(w, r)
		if method == "POST" && w.Code != 405 || method == "GET" && (w.Code != 206 || w.Body.String() != "body") || method == "HEAD" && w.Body.Len() != 0 {
			t.Fatal(method, w)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/logo.svg", nil))
	csp := w.Header().Get("Content-Security-Policy")
	if w.Code != 200 || !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "sandbox") {
		t.Fatal(w)
	}
	if w.Header().Get("ETag") != "" {
		t.Fatal("mutable files must not get permanent validators")
	}
	files["logo.svg"].Data = []byte("<svg>new</svg>")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/logo.svg", nil))
	if w.Body.String() != "<svg>new</svg>" {
		t.Fatal("stale mutable asset")
	}
}

func TestEmbeddedAssetValidators(t *testing.T) {
	h := security.Protect(security.Static(assets.Public))
	data, err := assets.Public.ReadFile("theme.css")
	if err != nil {
		t.Fatal(err)
	}
	tag := fmt.Sprintf("\"%x\"", sha256.Sum256(data))
	for _, tc := range []struct {
		name, method, match, ifRange string
		status                       int
		body                         string
	}{
		{"full", "GET", "", "", 200, string(data)},
		{"unchanged", "GET", tag, "", 304, ""},
		{"weak", "HEAD", "W/" + tag, "", 304, ""},
		{"stale", "GET", `"old"`, "", 200, string(data)},
		{"resume", "GET", "", tag, 206, string(data[:4])},
		{"restart", "GET", "", `"old"`, 200, string(data)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequest(tc.method, "/theme.css?v="+tc.name, nil)
			if tc.match != "" {
				r.Header.Set("If-None-Match", tc.match)
			}
			if tc.ifRange != "" {
				r.Header.Set("Range", "bytes=0-3")
				r.Header.Set("If-Range", tc.ifRange)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status || w.Body.String() != tc.body || w.Header().Get("ETag") != tag {
				t.Fatalf("status %d, bytes %d, headers %v", w.Code, w.Body.Len(), w.Header())
			}
		})
	}
	w := httptest.NewRecorder()
	w.Header().Set("ETag", `"custom"`)
	h.ServeHTTP(w, httptest.NewRequest("GET", "/theme.css", nil))
	if w.Header().Get("ETag") != `"custom"` {
		t.Fatal("overwrote caller's validator")
	}
}

func TestCacheAndPanic(t *testing.T) {
	m := observe.New(observe.Options{Logger: slog.New(slog.DiscardHandler)})
	mux := http.NewServeMux()
	cached := cache.HTTP(cache.NewMemory(4), cache.HTTPOptions{TTL: time.Minute})
	mux.Handle("GET /public", cached(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public")
		io.WriteString(w, "ok")
	})))
	mux.HandleFunc("GET /panic", func(w http.ResponseWriter, r *http.Request) { panic("private") })
	h := m.HTTP(security.Protect(mux))
	for _, want := range []string{"MISS", "HIT"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/public", nil))
		checkHeaders(t, w.Result().Header)
		if w.Header().Get("X-Cache") != want {
			t.Fatal(w)
		}
	}
	w := httptest.NewRecorder()
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	h.ServeHTTP(w, httptest.NewRequest("GET", "/public", nil))
	if w.Header().Get("Content-Security-Policy") != "default-src 'none'" {
		t.Fatal(w)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/panic", nil))
	checkHeaders(t, w.Result().Header)
	if w.Code != 500 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w)
	}
}

func TestRequestBoundaries(t *testing.T) {
	r := httptest.NewRequest("POST", "/", strings.NewReader("{}"))
	r.Header.Add("Content-Type", "application/json")
	r.Header.Add("Content-Type", "application/json")
	_, err := shanraq.Decode[struct{}](r, 32)
	if p, ok := errors.AsType[*shanraq.Problem](err); !ok || p.Status != 415 {
		t.Fatal(err)
	}
	server := shanraq.NewServer(http.NotFoundHandler())
	if server.MaxHeaderBytes != 64<<10 || server.ReadHeaderTimeout <= 0 || server.ReadTimeout <= 0 || server.WriteTimeout <= 0 || server.IdleTimeout <= 0 {
		t.Fatal("missing HTTP limits")
	}
}

func TestTLS(t *testing.T) {
	policy := security.Policy{HSTSMaxAge: time.Hour}
	server := httptest.NewTLSServer(policy.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	defer server.Close()
	client := server.Client()
	for _, origin := range []string{server.URL, "https://other.invalid"} {
		r, err := http.NewRequestWithContext(t.Context(), "POST", server.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Origin", origin)
		response, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		checkHeaders(t, response.Header)
		want := 204
		if origin != server.URL {
			want = 403
		}
		if response.StatusCode != want || response.Header.Get("Strict-Transport-Security") != "max-age=3600" {
			t.Fatal(response.StatusCode, response.Header)
		}
	}
}

func TestMonitoredPolicy(t *testing.T) {
	policy := security.Policy{AllowedHosts: []string{"app.test"}, HSTSMaxAge: time.Minute}
	m := observe.New(observe.Options{})
	protected := policy.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		name string
		h    http.Handler
	}{
		{"adjacent", m.HTTP(protected)},
		{"wrapped", m.HTTP(http.HandlerFunc(protected.ServeHTTP))},
		{"metrics", m.Measure(protected)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var previous http.Header
			for _, test := range []struct {
				host, method string
				status       int
			}{
				{"app.test", "GET", 204}, {"app.test", "POST", 403}, {"other.test", "GET", 421},
			} {
				w := httptest.NewRecorder()
				r := httptest.NewRequest(test.method, "https://"+test.host+"/", nil)
				r.Header.Set("Sec-Fetch-Site", "cross-site")
				tc.h.ServeHTTP(w, r)
				h := w.Header()
				if w.Code != test.status || (test.host == "app.test" && h.Get("Strict-Transport-Security") != "max-age=60") {
					t.Fatal(w.Code, h)
				}
				checkHeaders(t, h)
				if previous != nil && previous.Get("X-Frame-Options") != "changed" {
					t.Fatal("reused previous response headers")
				}
				h["X-Frame-Options"][0] = "changed"
				previous = h
			}
			w := httptest.NewRecorder()
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
			w.Header().Set("Referrer-Policy", "")
			tc.h.ServeHTTP(w, httptest.NewRequest("GET", "https://app.test/", nil))
			if w.Header().Get("X-Frame-Options") != "SAMEORIGIN" || w.Header().Get("Referrer-Policy") != "no-referrer" {
				t.Fatal("upstream policy lost or empty field retained", w.Header())
			}
		})
	}
}

func TestStaticRevalidation(t *testing.T) {
	const url = "/brand/shanraq.svg"
	h := security.Protect(security.Static(assets.Public))
	first := httptest.NewRecorder()
	h.ServeHTTP(first, httptest.NewRequest("GET", url, nil))
	tag := first.Header().Get("ETag")
	csp := first.Header().Get("Content-Security-Policy")
	if tag == "" || !strings.Contains(csp, "sandbox") {
		t.Fatal(first.Header())
	}
	for _, tc := range []struct {
		method, match, encoding, override string
		status                            int
	}{
		{"GET", "", "", "", 304},
		{"HEAD", "", "", "", 304},
		{"GET", `"stale"`, "", "", 412},
		{"GET", "", "gzip", "", 200},
		{"GET", "", "", `"other"`, 200},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, url, nil)
		r.Header.Set("If-None-Match", tag)
		if tc.match != "" {
			r.Header.Set("If-Match", tc.match)
		}
		if tc.encoding != "" {
			w.Header().Set("Content-Encoding", tc.encoding)
		}
		if tc.override != "" {
			w.Header().Set("ETag", tc.override)
		}
		h.ServeHTTP(w, r)
		if w.Code != tc.status || w.Header().Get("Content-Security-Policy") != csp {
			t.Errorf("%+v: %d %v", tc, w.Code, w.Header())
		}
		if w.Code == 304 && (w.Body.Len() != 0 || w.Header().Get("ETag") != tag) {
			t.Errorf("invalid revalidation response %v", w.Header())
		}
	}
}
