package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"shanraq.com/jethttp/web"
)

func TestRecoveryAndFactorRejections(t *testing.T) {
	s, h, out := securitySetup(t)
	cookie := login(t, h)
	for _, path := range []string{"email/start", "email/confirm", "forgot", "reset", "mfa/start", "mfa/confirm", "mfa/disable", "mfa/recover", "password"} {
		request(t, h, "POST", "/auth/"+path, "null", 400, cookie)
	}
	request(t, h, "POST", "/auth/forgot", strings.Repeat(" ", 1025), 413)
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{"email/start", `{"password":"wrong","email":"sam@example.test"}`, 401},
		{"mfa/start", `{"password":"wrong"}`, 401},
		{"mfa/disable", `{"password":"wrong"}`, 401},
		{"reset", `{"username":"?"}`, 401},
		{"reset", `{"username":"missing"}`, 401},
		{"mfa/recover", `{"username":"missing","password":"a long test passphrase","code":"bogus"}`, 401},
		{"password", `{"current_password":"a long test passphrase","new_password":"a long test passphrase"}`, 422},
		{"password", `{"current_password":"a long test passphrase","new_password":"short"}`, 422},
	} {
		request(t, h, "POST", "/auth/"+tc.path, tc.body, tc.status, cookie)
	}
	if len(out) != 0 {
		t.Fatal("sent recovery message after failed reauthentication")
	}
	s.options.SendMail = func(context.Context, Mail) error { return errors.New("unavailable") }
	request(t, h, "POST", "/auth/email/start", `{"password":"a long test passphrase","email":"sam@example.test"}`, 503, cookie)
	if addr, err := s.VerifiedEmail(t.Context(), "sam"); err != nil || addr != "" {
		t.Fatal("address changed after delivery failed")
	}
}

func TestConfigurationAndSessionRevocation(t *testing.T) {
	ctx := t.Context()
	if NewPostgresStore(nil) != nil || NewSessionStore(nil) != nil {
		t.Fatal("nil database accepted")
	}
	if _, err := NewSessions(nil, SessionOptions{}); err == nil {
		t.Fatal("missing store")
	}
	for _, options := range []SessionOptions{
		{Roles: map[string][]string{" role": nil}},
		{Roles: map[string][]string{"owner": {"grant "}}},
		{SendMail: SMTP{}.Send},
	} {
		if _, err := NewSessions(NewMemoryStore(), options); err == nil {
			t.Fatal("invalid session configuration")
		}
	}
	for _, code := range []string{"bad\ncode", "123456"} {
		if err := (SMTP{}).Send(ctx, Mail{Code: code}); err == nil {
			t.Fatal("invalid message sent")
		}
	}
	s, h, _ := securitySetup(t)
	cookie := login(t, h)
	if err := s.CreateUser(ctx, "?", "test"); !errors.Is(err, ErrUsername) {
		t.Fatal(err)
	}
	if err := s.SetAccess(ctx, "sam", Access{Permissions: []string{"name "}}); !errors.Is(err, ErrAccess) {
		t.Fatal(err)
	}
	if _, err := s.identity(account{Access: Access{Roles: []string{"missing"}}}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := s.ResetPassword(ctx, "sam", "short"); !errors.Is(err, ErrPassword) {
		t.Fatal(err)
	}
	if err := s.RevokeAll(ctx, "missing"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := s.RevokeAll(ctx, "sam"); err != nil {
		t.Fatal(err)
	}
	request(t, h, "POST", "/auth/mfa/start", `{}`, 401, cookie)
	if err := s.SetDisabled(ctx, "sam", true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sam", "missing"} {
		if email, err := s.VerifiedEmail(ctx, name); err != nil || email != "" {
			t.Fatalf("unexpected delivery address: %s %v", email, err)
		}
	}
	if got := deviceLabel("Chrome/1 Edg/2 Windows"); got != "Edge on Windows" {
		t.Fatal(got)
	}
}

func TestRejectedCredentialsBeforeStorage(t *testing.T) {
	ctx := t.Context()
	var tokens Tokens
	for _, p := range []Principal{
		{Subject: " ", Expires: time.Now().Add(time.Hour)},
		{Subject: "sam", Expires: time.Now().Add(-time.Hour)},
		{Subject: "sam", Permissions: []string{"\xff"}, Expires: time.Now().Add(time.Hour)},
	} {
		if key, err := tokens.Issue(ctx, p); err == nil || key != "" {
			t.Fatal("invalid principal issued a token")
		}
	}
	if tokens.Revoke(ctx, "invalid") != ErrInvalid || tokens.RevokeSubject(ctx, "  ") != ErrInvalid {
		t.Fatal("invalid revocation accepted")
	}
	for _, header := range [][]string{nil, {"text/plain"}, {"application/json", "application/json"}} {
		r := sessionRequest(t, "POST", "https://example.test/auth/login", []byte("{}"))
		for _, v := range header {
			r.Header.Add("Content-Type", v)
		}
		if _, err := decode[credentials](r, 10); err == nil || err.Error() != "expected_json" {
			t.Fatalf("header %v: %v", header, err)
		}
	}
}

func TestOpenIDSetupAndCancellation(t *testing.T) {
	o, _ := testProvider(t)
	cfg := o.config
	cfg.JWKSURI = "https://issuer.test/keys"
	next := func(*web.Response, *web.Request) {}
	if _, err := o.WithOpenID(cfg, next); err != nil {
		t.Fatal(err)
	}
	if _, err := o.WithOpenID(cfg, nil); err == nil {
		t.Fatal("missing handler")
	}
	if _, err := (&Sessions{}).WithOpenID(cfg, next); err == nil {
		t.Fatal("missing cipher")
	}
	for _, modify := range []func(*OpenIDConfig){
		func(c *OpenIDConfig) { c.RedirectURI = "https://example.test/other" },
		func(c *OpenIDConfig) {
			c.Keys = map[string]string{"bad": "-----BEGIN PUBLIC KEY-----\nYQ==\n-----END PUBLIC KEY-----"}
			c.JWKSURI = ""
		},
		func(c *OpenIDConfig) { c.Users = map[string]string{"": "sam"} },
		func(c *OpenIDConfig) { c.Users = map[string]string{"name\n": "sam"} },
	} {
		bad := cfg
		modify(&bad)
		if _, err := o.WithOpenID(bad, next); err == nil {
			t.Fatal("invalid provider accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cfg.TokenEndpoint = "https://127.0.0.1/token"
	if _, err := exchangeCode(ctx, cfg, "code", "proof"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := providerRequest(ctx, "%zz", ""); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestInvalidPasswordRepresentations(t *testing.T) {
	for _, password := range []string{"", strings.Repeat("x", 4097)} {
		if _, err := HashPassword(password); err == nil {
			t.Fatal("invalid length accepted")
		}
	}
	for _, encoded := range []string{
		strings.Repeat("x", len(passwordPrefix)+66),
		passwordPrefix + strings.Repeat("x", 66),
		passwordPrefix + strings.Repeat("!", 22) + "$" + strings.Repeat("A", 43),
	} {
		if VerifyPassword(encoded, "test") {
			t.Fatal("invalid encoding accepted")
		}
	}
}

// Keep resume working so failures happen after authorization and before mutation.
type offlineAccountStore struct{ failingStore }

func (offlineAccountStore) disconnect(context.Context, string, string, [32]byte) error {
	return context.DeadlineExceeded
}

func TestAccountStoreUnavailableAfterLogin(t *testing.T) {
	s, h, out := securitySetup(t)
	cookie := login(t, h)
	original := s.store
	s.store = offlineAccountStore{failingStore{original}}
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "security", ""},
		{"DELETE", "devices/other", ""},
		{"POST", "mfa/confirm", "{}"},
		{"POST", "mfa/recover", accountJSON},
		{"POST", "email/confirm", "{}"},
		{"POST", "reset", `{"username":"sam"}`},
		{"POST", "password", "{}"},
	} {
		w := request(t, h, tc.method, "/auth/"+tc.path, tc.body, 500, cookie)
		if strings.Contains(w.Body.String(), "database") || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("unsafe failure in %s", tc.path)
		}
	}
	if err := s.sendReset(t.Context(), "sam"); err == nil || len(out) != 0 {
		t.Fatal("delivery despite unavailable account")
	}
	if address, err := s.VerifiedEmail(t.Context(), "sam"); err == nil || address != "" {
		t.Fatal("missing storage failure")
	}
	s.store = original
	request(t, h, "GET", "/auth/me", "", 200, cookie)
}

type interruptedResume struct {
	SessionStore
	cancel context.CancelFunc
	err    error
}

func (s interruptedResume) resume(context.Context, [32]byte, time.Time, time.Time) (account, error) {
	if s.cancel != nil {
		s.cancel()
	}
	return account{Username: "sam", Access: Access{Roles: []string{"retired"}}}, s.err
}

func TestBearerInterruptedLookup(t *testing.T) {
	const token = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	s, err := NewSessions(NewMemoryStore(), SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeAPI(t.Context(), "malformed"); err != nil {
		t.Fatal(err)
	}
	if c, err := s.ResolveBearer(t.Context(), "malformed"); err != nil || c.Subject != "" {
		t.Fatal("malformed token")
	}
	for _, tc := range []struct {
		name           string
		before, during bool
		storeErr, want error
	}{
		{"cancelled", true, false, nil, context.Canceled},
		{"cancelled during read", false, true, nil, context.Canceled},
		{"offline", false, false, context.DeadlineExceeded, context.DeadlineExceeded},
		{"role removed", false, false, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.before {
				cancel()
			}
			store := interruptedResume{SessionStore: NewMemoryStore(), err: tc.storeErr}
			if tc.during {
				store.cancel = cancel
			}
			s.store = store
			claims, err := s.ResolveBearer(ctx, token)
			if !errors.Is(err, tc.want) || claims.Subject != "" || len(claims.Roles)+len(claims.Permissions) != 0 {
				t.Fatalf("claims %v err %v", claims, err)
			}
		})
	}
}
