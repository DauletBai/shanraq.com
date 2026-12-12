package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMemberWorkflow(t *testing.T) {
	h := routes(t.TempDir())
	var cookie *http.Cookie
	request := func(method, path, body string, want int) *http.Response {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Shanraq-Request", "1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, want)
		}
		return w.Result()
	}

	request("GET", "/", "", 200)
	request("GET", "/app.js", "", 200)
	request("GET", "/reports", "", 401)
	const data = `{"username":"member","password":"example passphrase"}`
	request("POST", "/auth/register", data, 201)
	cookies := request("POST", "/auth/login", data, 204).Cookies()
	if len(cookies) != 1 {
		t.Fatal("expected a session cookie")
	}
	cookie = cookies[0]
	request("GET", "/auth/me", "", 200)
	request("GET", "/reports", "", 204)
	request("GET", "/admin", "", 403)
	request("POST", "/auth/logout", "{}", 204)
	request("GET", "/reports", "", 401)
}
