package auth

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json/v2"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com/jethttp/web"
)

func securitySetup(t *testing.T) (*Sessions, *web.Routes, chan Mail) {
	t.Helper()
	key := make([]byte, 32)
	rand.Read(key)
	out := make(chan Mail, 5)
	s, err := NewSessions(NewMemoryStore(), SessionOptions{SecurityKey: key, SendMail: func(_ context.Context, m Mail) error { out <- m; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CreateUser(t.Context(), "sam", "a long test passphrase"); err != nil {
		t.Fatal(err)
	}
	mux := new(web.Routes)
	s.Register(mux)
	return s, mux, out
}

func TestFactorVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	// RFC 6238, Appendix B, truncated to six digits.
	for seconds, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 20000000000: "353130"} {
		if got := totp(secret, seconds/30); got != want {
			t.Errorf("%d: %s", seconds, got)
		}
	}
	for _, key := range [][]byte{make([]byte, 32), []byte("short")} {
		if _, err := NewSessions(NewMemoryStore(), SessionOptions{SecurityKey: key}); err == nil {
			t.Fatal("accepted invalid key")
		}
	}
}

func TestMFA(t *testing.T) {
	s, h, _ := securitySetup(t)
	now := time.Now()
	s.now = func() time.Time { return now }
	h.Handle("GET /protected", s.RequireMFA()(func(w *web.Response, _ *web.Request) { w.WriteHeader(204) }))
	current, other := login(t, h), login(t, h)
	request(t, h, "GET", "/protected", "", 403, current)
	w := request(t, h, "POST", "/auth/mfa/start", `{"password":"a long test passphrase"}`, 200, current)
	var setup map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &setup); err != nil {
		t.Fatal(err)
	}
	secret, err := base32.StdEncoding.DecodeString(setup["secret"])
	if err != nil || len(secret) != 20 {
		t.Fatal("bad secret")
	}
	code := totp(secret, now.Unix()/30)
	confirm := fmt.Sprintf(`{"ticket":%q,"code":%q}`, setup["ticket"], code)
	request(t, h, "POST", "/auth/mfa/confirm", confirm, 401, other)
	w = request(t, h, "POST", "/auth/mfa/confirm", confirm, 200, current)
	var result map[string]string
	if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	rescue := result["recovery_code"]
	a, _ := s.store.load(t.Context(), "sam")
	if len(rescue) < 20 || a.RescueHash == rescue || a.Factor == setup["secret"] || a.Factor == "" {
		t.Fatal("missing or unprotected credentials")
	}
	request(t, h, "GET", "/auth/me", "", 401, current)
	request(t, h, "GET", "/auth/me", "", 401, other)
	request(t, h, "POST", "/auth/login", accountJSON, 401)
	credentials := func(code string) string { return strings.TrimSuffix(accountJSON, "}") + `,"code":"` + code + `"}` }
	request(t, h, "POST", "/auth/login", credentials(code), 401)
	if reply := apiLogin(t, s, accountJSON, 401); !strings.Contains(string(reply.Body), "mfa_required") {
		t.Fatal("API should require the enrolled second factor")
	}
	apiLogin(t, s, credentials(code), 401)
	now = now.Add(time.Minute)
	apiLogin(t, s, credentials(totp(secret, now.Unix()/30)), 200)
	now = now.Add(time.Minute)
	code = totp(secret, now.Unix()/30)
	w = request(t, h, "POST", "/auth/login", credentials(code), 204)
	current = sessionCookie(t, w)
	request(t, h, "GET", "/protected", "", 204, current)
	request(t, h, "POST", "/auth/login", credentials(code), 401)
	request(t, h, "POST", "/auth/mfa/disable", credentials(code), 401, current)
	request(t, h, "POST", "/auth/mfa/recover", credentials(rescue), 204)
	request(t, h, "GET", "/auth/me", "", 401, current)
	request(t, h, "POST", "/auth/mfa/recover", credentials(rescue), 401)
	login(t, h)
}

func TestFactorRace(t *testing.T) {
	s, _, _ := securitySetup(t)
	ctx := t.Context()
	a, _ := s.store.load(ctx, "sam")
	a.Factor = s.seal("totp:sam", []byte("12345678901234567890"))
	if err := s.store.replace(ctx, a); err != nil {
		t.Fatal(err)
	}
	a, _ = s.store.load(ctx, "sam")
	var wg sync.WaitGroup
	var accepted atomic.Int32
	for range 16 {
		wg.Go(func() {
			if s.store.consume(ctx, a, 10) == nil {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatal("code accepted more than once")
	}
	if err := s.store.replace(ctx, a); err != nil {
		t.Fatal(err)
	}
	a, _ = s.store.load(ctx, "sam")
	if err := s.store.consume(ctx, a, 10); err == nil {
		t.Fatal("stale account update allowed replay")
	}
}

func TestRecovery(t *testing.T) {
	s, h, out := securitySetup(t)
	current, other := login(t, h), login(t, h)
	request(t, h, "POST", "/auth/email/start", `{"email":"a@example.test\r\nBcc: test@example.test","password":"a long test passphrase"}`, 422, current)
	request(t, h, "POST", "/auth/email/start", `{"email":"sam@example.test","password":"a long test passphrase"}`, 202, current)
	verify := <-out
	if verify.To != "sam@example.test" {
		t.Fatal("wrong recipient")
	}
	if address, err := s.VerifiedEmail(t.Context(), "sam"); err != nil || address != "" {
		t.Fatal("unverified destination")
	}
	if err := s.sendReset(t.Context(), "sam"); err != nil || len(out) != 0 {
		t.Fatal("sent to unverified address")
	}
	confirm := fmt.Sprintf(`{"token":%q}`, verify.Code)
	request(t, h, "POST", "/auth/email/confirm", confirm, 401, other)
	request(t, h, "POST", "/auth/email/confirm", confirm, 204, current)
	if address, err := s.VerifiedEmail(t.Context(), "sam"); err != nil || address != verify.To {
		t.Fatal("missing verified destination")
	}
	request(t, h, "GET", "/auth/me", "", 401, other)
	current = login(t, h)
	missing := request(t, h, "POST", "/auth/forgot", `{"username":"unknown"}`, 202)
	valid := request(t, h, "POST", "/auth/forgot", `{"username":"sam"}`, 202)
	if missing.Body.String() != valid.Body.String() {
		t.Fatal("account disclosure")
	}
	var reset Mail
	select {
	case reset = <-out:
	case <-time.After(3 * time.Second):
		t.Fatal("mail timeout")
	}
	if reset.To != verify.To || reset.Code == verify.Code {
		t.Fatal("bad recovery mail")
	}
	body := func(token string) string {
		return fmt.Sprintf(`{"username":"sam","token":%q,"new_password":"a different long password"}`, token)
	}
	request(t, h, "POST", "/auth/reset", body(verify.Code), 401)
	request(t, h, "POST", "/auth/reset", body(reset.Code+"x"), 401)
	request(t, h, "POST", "/auth/reset", body(reset.Code), 204)
	request(t, h, "GET", "/auth/me", "", 401, current)
	request(t, h, "POST", "/auth/reset", body(reset.Code), 401)
	request(t, h, "POST", "/auth/login", accountJSON, 401)
	request(t, h, "POST", "/auth/login", strings.Replace(accountJSON, "a long test passphrase", "a different long password", 1), 204)
}

func TestTicketExpiry(t *testing.T) {
	s, _, _ := securitySetup(t)
	now := time.Now()
	s.now = func() time.Time { return now }
	a, _ := s.store.load(t.Context(), "sam")
	key := [32]byte{1}
	token, err := s.issue(a, "verify", "test", key, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.readTicket(token, "reset", a, key); err == nil {
		t.Fatal("wrong purpose")
	}
	now = now.Add(15 * time.Minute)
	if _, err = s.readTicket(token, "verify", a, key); err == nil {
		t.Fatal("expired")
	}
}

func TestDeviceOwnershipAndActivity(t *testing.T) {
	s, h, _ := securitySetup(t)
	current, other := login(t, h), login(t, h)
	if err := s.CreateUser(t.Context(), "bob", "a long test passphrase"); err != nil {
		t.Fatal(err)
	}
	bob := sessionCookie(t, request(t, h, "POST", "/auth/login", strings.Replace(accountJSON, "Sam", "bob", 1), 204))
	w := request(t, h, "GET", "/auth/security", "", 200, current)
	var overview securityOverview
	if err := json.Unmarshal(w.Body.Bytes(), &overview); err != nil {
		t.Fatal(err)
	}
	if len(overview.Devices) != 2 || len(overview.Events) != 3 || strings.Contains(w.Body.String(), current) || strings.Contains(w.Body.String(), "bob") {
		t.Fatal("invalid device list or activity")
	}
	var path string
	for _, device := range overview.Devices {
		if device.Current {
			request(t, h, "DELETE", "/auth/devices/"+device.ID, "", 404, current)
		} else {
			path = "/auth/devices/" + device.ID
		}
	}
	if path == "" {
		t.Fatal("missing other device")
	}
	request(t, h, "DELETE", path, "", 404, bob)
	request(t, h, "GET", "/auth/me", "", 200, other)
	request(t, h, "DELETE", path, "", 204, current)
	request(t, h, "GET", "/auth/me", "", 401, other)
	w = request(t, h, "GET", "/auth/security", "", 200, current)
	if !strings.Contains(w.Body.String(), "device_revoked") {
		t.Fatal("missing event")
	}
	if n, err := s.PurgeEvents(t.Context(), time.Now().Add(time.Hour)); err != nil || n != 6 {
		t.Fatalf("purge %d %v", n, err)
	}
}

func TestResetPreservesFactor(t *testing.T) {
	s, h, out := securitySetup(t)
	ctx := t.Context()
	secret := []byte("12345678901234567890")
	if err := s.change(ctx, "sam", "mfa_enabled", func(a *account) {
		a.Email = "sam@example.test"
		a.Factor = s.seal("totp:sam", secret)
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.sendReset(ctx, "sam"); err != nil {
		t.Fatal(err)
	}
	token := (<-out).Code
	body := fmt.Sprintf(`{"username":"sam","token":%q,"new_password":"new password after reset"}`, token)
	request(t, h, "POST", "/auth/reset", body, 204)
	plain := `{"username":"sam","password":"new password after reset"}`
	w := request(t, h, "POST", "/auth/login", plain, 401)
	if !strings.Contains(w.Body.String(), "mfa_required") {
		t.Fatal("second factor missing after reset")
	}
	now := time.Now()
	s.now = func() time.Time { return now }
	loginBody := strings.TrimSuffix(plain, "}") + fmt.Sprintf(`,"code":%q}`, totp(secret, now.Unix()/30))
	current := sessionCookie(t, request(t, h, "POST", "/auth/login", loginBody, 204))
	now = now.Add(30 * time.Second)
	request(t, h, "POST", "/auth/mfa/disable", fmt.Sprintf(`{"password":"new password after reset","code":%q}`, totp(secret, now.Unix()/30)), 204, current)
	request(t, h, "GET", "/auth/me", "", 401, current)
	request(t, h, "POST", "/auth/login", plain, 204)
}
