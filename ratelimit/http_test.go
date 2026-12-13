package ratelimit

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"shanraq.com"
	"shanraq.com/auth"
	"shanraq.com/cache"
)

func request(t *testing.T, h http.Handler, remote, token string, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", "/report", nil)
	r.RemoteAddr = remote
	r.Header.Set("X-Forwarded-For", remote)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("got %d %s, want %d", w.Code, w.Body, want)
	}
	if want >= 400 && w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Header())
	}
	return w
}

func ok(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }

func TestIPAndFailures(t *testing.T) {
	l := NewMemory(2)
	h := l.HTTP(Policy{"read", 2500 * time.Millisecond, 1}, ByIP)(http.HandlerFunc(ok))
	request(t, h, "192.0.2.1:5000", "", 204)
	w := request(t, h, "[::ffff:192.0.2.1]:6000", "", 429)
	if w.Header().Get("Retry-After") != "3" || w.Body.String() != `{"error":"rate_limited"}` {
		t.Fatal(w.Header(), w.Body)
	}
	request(t, h, "2001:db8::1", "", 204)
	request(t, h, "[2001:db8:0::1]:80", "", 429)
	request(t, h, "missing", "", 403)
	w = request(t, h, "192.0.2.2", "", 503)
	if w.Header().Get("Retry-After") != "" || w.Body.String() != `{"error":"rate_limit_unavailable"}` {
		t.Fatal(w.Header(), w.Body)
	}
	request(t, h, "192.0.2.1", "", 429)
}

func TestAuthenticatedQuotas(t *testing.T) {
	token := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat(s, 32))) }
	a, b, c := token("a"), token("b"), token("c")
	lookup := func(_ context.Context, d [32]byte) (auth.Principal, error) {
		p := auth.Principal{Subject: "alice", Expires: time.Now().Add(time.Hour)}
		switch d {
		case sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b)):
		case sha256.Sum256([]byte(c)):
			p.Subject = "bob"
		default:
			return auth.Principal{}, auth.ErrInvalid
		}
		return p, nil
	}
	l := NewMemory(8)
	p := Policy{"report", time.Minute, 1}
	for _, by := range []KeyFunc{ByUser, ByAPIKey} {
		unverified := l.HTTP(p, by)(http.HandlerFunc(ok))
		request(t, unverified, "192.0.2.1", a, 403)
	}
	users := shanraq.Chain(http.HandlerFunc(ok), auth.Require(lookup), l.HTTP(p, ByUser))
	request(t, users, "192.0.2.1", token("d"), 401)
	request(t, users, "192.0.2.1", a, 204)
	request(t, users, "192.0.2.2", b, 429)
	request(t, users, "192.0.2.1", c, 204)
	keys := shanraq.Chain(http.HandlerFunc(ok), auth.Require(lookup), l.HTTP(p, ByAPIKey))
	request(t, keys, "192.0.2.1", a, 204)
	request(t, keys, "192.0.2.1", b, 204)
	request(t, keys, "192.0.2.2", a, 429)
}

func TestLimitIncludesCacheHits(t *testing.T) {
	l := NewMemory(10)
	calls := 0
	h := shanraq.Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Cache-Control", "public")
		w.Write([]byte("ok"))
	}), l.HTTP(Policy{"read", time.Minute, 2}, ByIP), cache.HTTP(cache.NewMemory(1), cache.HTTPOptions{TTL: time.Minute}))
	request(t, h, "192.0.2.1", "", 200)
	if w := request(t, h, "192.0.2.1", "", 200); w.Header().Get("X-Cache") != "HIT" {
		t.Fatal(w.Header())
	}
	request(t, h, "192.0.2.1", "", 429)
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestSessionQuota(t *testing.T) {
	sessions, err := auth.NewSessions(auth.NewMemoryStore(), auth.SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.CreateUser(t.Context(), "sam", "a long test passphrase"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	sessions.Register(mux)
	l := NewMemory(2)
	p := Policy{"profile", time.Minute, 1}
	mux.Handle("GET /profile", shanraq.Chain(http.HandlerFunc(ok), sessions.Require(), l.HTTP(p, ByUser)))
	for _, want := range []int{204, 429} {
		login := httptest.NewRequest("POST", "https://example.test/auth/login", strings.NewReader(`{"username":"sam","password":"a long test passphrase"}`))
		login.Header.Set("Content-Type", "application/json")
		login.Header.Set("X-Shanraq-Request", "1")
		login.Header.Set("Origin", "https://example.test")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, login)
		cookies := w.Result().Cookies()
		if w.Code != 204 || len(cookies) != 1 {
			t.Fatal(w.Code, w.Body)
		}
		r := httptest.NewRequest("GET", "https://example.test/profile", nil)
		r.AddCookie(cookies[0])
		w = httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(w.Code, w.Body)
		}
	}
}
