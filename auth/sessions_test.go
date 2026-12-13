package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const accountJSON = `{"username":"Sam","password":"a long test passphrase"}`

func request(t *testing.T, h http.Handler, method, path, body string, code int, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Shanraq-Request", "1")
	r.Header.Set("Origin", "https://example.test")
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != code {
		t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, code, w.Body)
	}
	if code != 404 && w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing cache control")
	}
	return w
}

func login(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	w := request(t, h, "POST", "/auth/login", accountJSON, 204)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("expected a session cookie")
	}
	c := cookies[0]
	if c.Name != cookieName || !c.Secure || !c.HttpOnly || c.Domain != "" || c.Path != "/" || c.SameSite != http.SameSiteLaxMode || !validToken(c.Value) {
		t.Fatal("invalid session cookie")
	}
	return c
}

func TestSessions(t *testing.T) {
	ctx := t.Context()
	roles := map[string][]string{"editor": {"read", "write"}, "admin": {"manage"}}
	s, err := NewSessions(NewMemoryStore(), SessionOptions{AllowRegistration: true, Roles: roles})
	if err != nil {
		t.Fatal(err)
	}
	roles["editor"][0] = "manage"
	mux := http.NewServeMux()
	s.Register(mux)
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := Current(r.Context())
		name, authenticated := Subject(r.Context())
		if !ok || !authenticated || id.Username != name || name != "sam" || id.Can("manage") {
			t.Fatal("unexpected identity")
		}
		w.WriteHeader(204)
	})
	mux.Handle("GET /edit", s.Require("read", "write", "publish")(page))
	mux.Handle("GET /admin", s.RequireRole("admin")(page))
	mux.Handle("GET /editor", s.RequireRole("editor")(page))
	request(t, mux, "POST", "/auth/register", `{"username":"sam","password":"short"}`, 422)
	request(t, mux, "POST", "/auth/register", `{"username":"sam","password":"a long test passphrase","roles":["admin"]}`, 400)
	request(t, mux, "POST", "/auth/register", accountJSON, 201)
	request(t, mux, "POST", "/auth/register", accountJSON, 409)
	wrong := request(t, mux, "POST", "/auth/login", `{"username":"sam","password":"wrong"}`, 401)
	missing := request(t, mux, "POST", "/auth/login", `{"username":"missing","password":"wrong"}`, 401)
	if wrong.Body.String() != missing.Body.String() || wrong.Header().Get("Set-Cookie") != "" {
		t.Fatal("inconsistent denial")
	}
	request(t, mux, "GET", "/edit", "", 401)
	c := login(t, mux)
	request(t, mux, "GET", "/edit", "", 403, c)
	request(t, mux, "GET", "/auth/me", "", 401, c, c)
	if err = s.SetAccess(ctx, "sam", Access{Roles: []string{"unknown"}}); !errors.Is(err, ErrAccess) {
		t.Fatal(err)
	}
	if err = s.SetAccess(ctx, "sam", Access{Roles: []string{"editor"}, Permissions: []string{"publish", "read"}}); err != nil {
		t.Fatal(err)
	}
	request(t, mux, "GET", "/auth/me", "", 401, c)
	c = login(t, mux)
	me := request(t, mux, "GET", "/auth/me", "", 200, c)
	if me.Body.String() != `{"username":"sam","roles":["editor"],"permissions":["publish","read","write"]}` {
		t.Fatalf("identity: %s", me.Body)
	}
	request(t, mux, "GET", "/edit", "", 204, c)
	request(t, mux, "GET", "/editor", "", 204, c)
	request(t, mux, "GET", "/admin", "", 403, c)
	rotated := request(t, mux, "POST", "/auth/login", accountJSON, 204, c).Result().Cookies()[0]
	if rotated.Value == c.Value {
		t.Fatal("reused session")
	}
	request(t, mux, "GET", "/auth/me", "", 401, c)
	other := login(t, mux)
	cleared := request(t, mux, "POST", "/auth/logout", "", 204, rotated).Result().Cookies()[0]
	if cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Fatal("cookie not cleared")
	}
	request(t, mux, "GET", "/auth/me", "", 401, rotated)
	request(t, mux, "GET", "/auth/me", "", 200, other)
	c = login(t, mux)
	request(t, mux, "POST", "/auth/logout-all", "", 204, other)
	request(t, mux, "GET", "/auth/me", "", 401, c)
	request(t, mux, "GET", "/auth/me", "", 401, other)
}

func TestSessionPasswordAndDisable(t *testing.T) {
	ctx := t.Context()
	s, err := NewSessions(NewMemoryStore(), SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	request(t, mux, "POST", "/auth/register", accountJSON, 404)
	if err = s.CreateUser(ctx, "sam", "a long test passphrase"); err != nil {
		t.Fatal(err)
	}
	c := login(t, mux)
	request(t, mux, "POST", "/auth/password", `{"current_password":"wrong","new_password":"another test passphrase"}`, 401, c)
	request(t, mux, "POST", "/auth/password", `{"current_password":"a long test passphrase","new_password":"another test passphrase"}`, 204, c)
	request(t, mux, "GET", "/auth/me", "", 401, c)
	request(t, mux, "POST", "/auth/login", accountJSON, 401)
	updated := strings.Replace(accountJSON, "a long test", "another test", 1)
	c = request(t, mux, "POST", "/auth/login", updated, 204).Result().Cookies()[0]
	if err = s.SetDisabled(ctx, "sam", true); err != nil {
		t.Fatal(err)
	}
	request(t, mux, "GET", "/auth/me", "", 401, c)
	request(t, mux, "POST", "/auth/login", updated, 401)
	if err = s.ResetPassword(ctx, "sam", "a long test passphrase"); err != nil {
		t.Fatal(err)
	}
	if err = s.SetDisabled(ctx, "sam", false); err != nil {
		t.Fatal(err)
	}
	login(t, mux)
}

func TestSessionTimeouts(t *testing.T) {
	s, err := NewSessions(NewMemoryStore(), SessionOptions{Lifetime: 10 * time.Minute, IdleTimeout: 4 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.now = func() time.Time { return now }
	if err = s.CreateUser(t.Context(), "sam", "a long test passphrase"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	c := login(t, mux)
	idle := login(t, mux)
	for range 3 {
		now = now.Add(3 * time.Minute)
		request(t, mux, "GET", "/auth/me", "", 200, c)
	}
	if n, err := s.Prune(t.Context()); err != nil || n != 1 {
		t.Fatalf("prune: %d %v", n, err)
	}
	request(t, mux, "GET", "/auth/me", "", 401, idle)
	now = now.Add(time.Minute)
	request(t, mux, "GET", "/auth/me", "", 401, c)
}

func TestSessionRequestProtection(t *testing.T) {
	s, err := NewSessions(NewMemoryStore(), SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	for _, path := range []string{"/auth/login", "/auth/password", "/auth/logout", "/auth/logout-all"} {
		for _, origin := range []string{"", "https://other.test"} {
			r := httptest.NewRequest("POST", "https://example.test"+path, nil)
			if origin != "" {
				r.Header.Set("X-Shanraq-Request", "1")
				r.Header.Set("Origin", origin)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != 403 {
				t.Fatalf("%s: %d", path, w.Code)
			}
		}
	}
	for range 10 {
		request(t, mux, "POST", "/auth/login", `{"username":"sam","password":""}`, 401)
	}
	request(t, mux, "POST", "/auth/login", accountJSON, 429)
}

func TestConcurrentRevocation(t *testing.T) {
	store := NewMemoryStore()
	ctx := t.Context()
	if err := store.create(ctx, account{Username: "sam", Revision: 1}); err != nil {
		t.Fatal(err)
	}
	for revision := int64(1); revision <= 50; revision++ {
		a, err := store.load(ctx, "sam")
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		key := [32]byte{byte(revision)}
		var wg sync.WaitGroup
		wg.Go(func() {
			err := store.start(ctx, key, [32]byte{}, session{Username: "sam", Revision: revision, Expires: now.Add(time.Hour), IdleUntil: now.Add(time.Minute)})
			if err != nil && !errors.Is(err, ErrInvalid) {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if err := store.replace(ctx, a); err != nil {
				t.Error(err)
			}
		})
		wg.Wait()
		if _, err = store.resume(ctx, key, now, now.Add(time.Minute)); !errors.Is(err, ErrInvalid) {
			t.Fatal("stale login survived revocation")
		}
		if err = store.replace(ctx, a); !errors.Is(err, ErrConflict) {
			t.Fatal("accepted stale account update")
		}
	}
}

type failingStore struct{ SessionStore }

func (failingStore) load(context.Context, string) (account, error) {
	return account{}, errors.New("internal database error")
}

func TestSessionStoreFailure(t *testing.T) {
	s, err := NewSessions(failingStore{NewMemoryStore()}, SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	w := request(t, mux, "POST", "/auth/login", accountJSON, 500)
	if strings.Contains(w.Body.String(), "database") || w.Header().Get("Set-Cookie") != "" {
		t.Fatal("leaked storage details")
	}
}

func TestSessionPolicy(t *testing.T) {
	for _, options := range []SessionOptions{
		{IdleTimeout: time.Hour, Lifetime: time.Minute},
		{DefaultRoles: []string{"unknown"}},
		{Roles: map[string][]string{"user": {""}}},
	} {
		if _, err := NewSessions(NewMemoryStore(), options); err == nil {
			t.Fatal("accepted invalid policy")
		}
	}
	defaults := []string{"member"}
	s, err := NewSessions(NewMemoryStore(), SessionOptions{DefaultRoles: defaults, Roles: map[string][]string{"member": {"read"}}})
	if err != nil {
		t.Fatal(err)
	}
	defaults[0] = "other"
	if err = s.CreateUser(t.Context(), "sam", "a long test passphrase"); err != nil {
		t.Fatal(err)
	}
	a, err := s.store.load(t.Context(), "sam")
	if err != nil {
		t.Fatal(err)
	}
	i, err := s.identity(a)
	if err != nil || !i.HasRole("member") || !i.Can("read") || i.Can("write") {
		t.Fatal("bad default access")
	}
}

func TestAmbiguousSessionHeaders(t *testing.T) {
	h := new(Sessions).guard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("unexpected call") }))
	for _, key := range []string{"X-Shanraq-Request", "Origin", "Sec-Fetch-Site"} {
		r := httptest.NewRequest("POST", "https://example.test/", nil)
		r.Header.Set("X-Shanraq-Request", "1")
		r.Header.Set("Origin", "https://example.test")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Add(key, r.Header.Get(key))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(key, w)
		}
	}
}

func TestStreamAccess(t *testing.T) {
	store := NewMemoryStore()
	s, err := NewSessions(store, SessionOptions{AllowRegistration: true, IdleTimeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.now = func() time.Time { return now }
	mux := http.NewServeMux()
	s.Register(mux)
	request(t, mux, "POST", "/auth/register", accountJSON, 201)
	if err := s.SetAccess(t.Context(), "sam", Access{Permissions: []string{"orders.read"}}); err != nil {
		t.Fatal(err)
	}
	check := s.StreamAccess("orders.read")
	r := httptest.NewRequest("GET", "https://example.test/events", nil)
	if check(r) {
		t.Fatal("anonymous access")
	}
	c := login(t, mux)
	r.AddCookie(c)
	now = now.Add(45 * time.Second)
	if !check(r) || s.StreamAccess("orders.write")(r) {
		t.Fatal("wrong permissions")
	}
	now = now.Add(20 * time.Second)
	if check(r) {
		t.Fatal("stream extended session")
	}
	c = login(t, mux)
	r.Header.Del("Cookie")
	r.AddCookie(c)
	if !check(r) {
		t.Fatal("fresh session rejected")
	}
	request(t, mux, "POST", "/auth/logout", "", 204, c)
	if check(r) {
		t.Fatal("revoked session accepted")
	}
}
