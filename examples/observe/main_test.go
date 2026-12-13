package main

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDashboard(t *testing.T) {
	var logs bytes.Buffer
	h := routes(&logs)
	check := func(method, path string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, nil)
		if method == "POST" {
			r.Header.Set("X-Shanraq-Request", "1")
		}
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s returned %d", path, w.Code)
		}
		return w
	}
	check("GET", "/", 200)
	check("GET", "/api/fast", 204)
	check("GET", "/api/missing", 404)
	w := check("GET", "/api/panic", 500)
	if id := w.Header().Get("X-Request-ID"); id == "" || !strings.Contains(logs.String(), id) {
		t.Fatal("uncorrelated panic")
	}
	check("GET", "/readyz", 200)
	check("POST", "/dependency/offline", 204)
	check("GET", "/readyz", 503)
	check("GET", "/healthz", 200)
	check("POST", "/dependency/online", 204)
	check("GET", "/readyz", 200)
	check("GET", "/snapshot", 200)
	if !strings.Contains(check("GET", "/metrics", 200).Body.String(), "shanraq_http_request_duration_seconds_count 3\n") {
		t.Fatal("monitoring traffic counted")
	}
}
