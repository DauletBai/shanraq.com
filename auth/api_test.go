package auth

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"shanraq.com/internal/jettest"
	"shanraq.com/jethttp"
	"shanraq.com/resource"
)

func apiLogin(t *testing.T, s *Sessions, body string, status int) jethttp.Reply {
	t.Helper()
	r := s.LoginAPI(t.Context(), jethttp.Input{Method: "POST", Body: []byte(body)})
	if r.Status != status || (status != 200 && strings.Contains(string(r.Body), "access_token")) {
		t.Fatalf("login status %d, want %d without credential leaks", r.Status, status)
	}
	return r
}

func apiToken(t *testing.T, s *Sessions) string {
	t.Helper()
	return decodeAPIReply(t, s, apiLogin(t, s, accountJSON, 200).Body)
}

func decodeAPIReply(t *testing.T, s *Sessions, body []byte) string {
	t.Helper()
	var out struct {
		Token   string    `json:"access_token"`
		Expires time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(body, &out); err != nil || !ValidTokenFormat(out.Token) || !out.Expires.After(s.now()) {
		t.Fatal("invalid API credentials")
	}
	return out.Token
}

func TestAPISessionBoundaries(t *testing.T) {
	s, h, _ := securitySetup(t)
	now := time.Now()
	s.now = func() time.Time { return now }
	ctx := t.Context()
	apiLogin(t, s, `{"username":"sam","roles":["owner"]}`, 400)
	apiLogin(t, s, `{"username":"sam","password":"incorrect"}`, 401)
	cookie := login(t, h)
	token := apiToken(t, s)
	denied := func(v string) {
		t.Helper()
		if claims, err := s.ResolveBearer(ctx, v); err != nil || claims.Subject != "" {
			t.Fatal("unexpected grant or error")
		}
	}
	denied(cookie)
	request(t, h, "GET", "/auth/me", "", 401, token)
	if err := s.RevokeAPI(ctx, cookie); err != nil {
		t.Fatal(err)
	}
	request(t, h, "GET", "/auth/me", "", 200, cookie)
	if err := s.RevokeAPI(ctx, token); err != nil {
		t.Fatal(err)
	}
	denied(token)
	request(t, h, "GET", "/auth/me", "", 200, cookie)
	token = apiToken(t, s)
	if err := s.SetAccess(ctx, "sam", Access{Permissions: []string{"read"}}); err != nil {
		t.Fatal(err)
	}
	denied(token)
	request(t, h, "GET", "/auth/me", "", 401, cookie)
	token = apiToken(t, s)
	now = now.Add(s.options.IdleTimeout)
	denied(token)
	for range 10 {
		if !s.attempts.begin("sam", now) {
			t.Fatal("limiter did not reset")
		}
		s.attempts.end()
	}
	apiLogin(t, s, accountJSON, 429)
}

func TestAPIBearerOnConnection(t *testing.T) {
	ctx := t.Context()
	s, err := NewSessions(NewMemoryStore(), SessionOptions{Roles: map[string][]string{"reader": {"read"}}, DefaultRoles: []string{"reader"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CreateUser(ctx, "sam", "a long test passphrase"); err != nil {
		t.Fatal(err)
	}
	loginServer, err := jethttp.New(jethttp.Config{Host: "login.test", AllowAnonymous: true}, []jethttp.Endpoint{
		{Method: "POST", Path: "/sessions", Handle: s.LoginAPI},
	})
	if err != nil {
		t.Fatal(err)
	}
	client := apiConnection(t, loginServer)
	if _, err = fmt.Fprintf(client, "POST /sessions HTTP/1.1\r\nHost: login.test\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(accountJSON), accountJSON); err != nil {
		t.Fatal(err)
	}
	res, payload := jettest.Read(t, bufio.NewReader(client), "POST", 200)
	if res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("Set-Cookie") != "" || strings.Contains(payload, "passphrase") {
		t.Fatal("API login must return only uncached API credentials")
	}
	token := decodeAPIReply(t, s, []byte(payload))
	rules := map[resource.Operation]string{resource.List: "read", resource.Create: "write"}
	allow := resource.ByPermission(rules)
	rules[resource.Create] = "read"
	if allow(ctx, "sam", resource.List, 0) {
		t.Fatal("unverified identity")
	}
	routes := []jethttp.Endpoint{{Method: "GET", Path: "/books", Handle: func(ctx context.Context, in jethttp.Input) jethttp.Reply {
		id, ok := Current(ctx)
		name, found := Subject(ctx)
		if !ok || !found || name != "sam" || in.Subject != name || !id.Can("read") || !id.HasRole("reader") || jethttp.RequestID(ctx) == "" {
			return jethttp.Reply{Status: 500}
		}
		id.Permissions[0] = "write"
		if !allow(ctx, name, resource.List, 0) || allow(ctx, "bob", resource.List, 0) || allow(ctx, name, resource.Create, 0) || allow(ctx, name, resource.Delete, 1) {
			return jethttp.Reply{Status: 403}
		}
		return jethttp.JSON(200, name)
	}}}
	cfg := jethttp.Config{Host: "example.test", ResolveBearer: func(ctx context.Context, tok string) (jethttp.Claims, error) {
		if tok == "unavailable" {
			return jethttp.Claims{Subject: "sam"}, errors.New("private failure")
		}
		return s.ResolveBearer(ctx, tok)
	}}
	bad := cfg
	bad.AllowAnonymous = true
	if _, err := jethttp.New(bad, routes); err == nil {
		t.Fatal("combined policies")
	}
	bad = cfg
	bad.Authenticate = func(context.Context, string) (string, bool) { return "sam", true }
	if _, err := jethttp.New(bad, routes); err == nil {
		t.Fatal("two verifiers")
	}
	server, err := jethttp.New(cfg, routes)
	if err != nil {
		t.Fatal(err)
	}
	c := apiConnection(t, server)
	r := bufio.NewReader(c)
	get := func(key string, status int) {
		t.Helper()
		if _, err := fmt.Fprintf(c, "GET /books HTTP/1.1\r\nHost: example.test\r\nAuthorization: Bearer %s\r\n\r\n", key); err != nil {
			t.Fatal(err)
		}
		resp, body := jettest.Read(t, r, "GET", status)
		if strings.Contains(body, "private failure") || strings.Contains(body, token) || status == 401 && resp.Header.Get("WWW-Authenticate") != "Bearer" {
			t.Fatal("unexpected response")
		}
	}
	get(token, 200)
	if err = s.RevokeAPI(ctx, token); err != nil {
		t.Fatal(err)
	}
	get(token, 401)
	get("unavailable", 503)
}

func apiConnection(t *testing.T, server *jethttp.Server) net.Conn {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	t.Cleanup(func() { server.Close() })
	go server.Serve(ln)
	c, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err = c.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return c
}
