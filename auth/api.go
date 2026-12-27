package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"shanraq.com/jethttp"
)

// Keep cookies and API tokens in disjoint namespaces even in a shared store.
func apiKey(token string) [32]byte {
	return sha256.Sum256([]byte("shanraq/api/v1\x00" + token))
}

// signIn keeps browser and API password checks, MFA and account revision checks
// together. Callers must acquire the shared attempt limiter before entering.
func (s *Sessions) signIn(ctx context.Context, in credentials, previous [32]byte, label string, digest func(string) [32]byte) (string, time.Time, error) {
	if err := ctx.Err(); err != nil {
		return "", time.Time{}, err
	}
	a, err := s.store.load(ctx, in.Username)
	if errors.Is(err, ErrInvalid) {
		a.Hash = dummyHash
	} else if err != nil {
		return "", time.Time{}, err
	}
	if !VerifyPassword(a.Hash, in.Password) || err != nil || a.Disabled {
		s.record(ctx, a.Username, "login_failed")
		return "", time.Time{}, ErrInvalid
	}
	if a.Factor != "" && in.Code == "" {
		return "", time.Time{}, &sessionProblem{401, "mfa_required"}
	}
	if err := ctx.Err(); err != nil {
		return "", time.Time{}, err
	}
	if err := s.verifyFactor(ctx, a, in.Code); err != nil {
		s.record(ctx, a.Username, "mfa_failed")
		return "", time.Time{}, err
	}
	return s.startSession(ctx, a, previous, label, digest)
}

func (s *Sessions) startSession(ctx context.Context, a account, previous [32]byte, label string, digest func(string) [32]byte) (string, time.Time, error) {
	if _, err := s.identity(a); err != nil {
		return "", time.Time{}, err
	}
	var secret [32]byte
	rand.Read(secret[:])
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	now := s.now()
	v := session{Username: a.Username, Revision: a.Revision, Expires: now.Add(s.options.Lifetime), IdleUntil: now.Add(s.options.IdleTimeout),
		Device: Device{Started: now, LastSeen: now, Label: label}}
	if err := s.store.start(ctx, digest(token), previous, v); err != nil {
		return "", time.Time{}, err
	}
	s.record(ctx, a.Username, "signed_in")
	return token, v.Expires, nil
}

// LoginAPI issues a bearer session for a non-browser client. Register only on
// a dedicated anonymous POST route behind TLS. Never log the body or reply.
func (s *Sessions) LoginAPI(ctx context.Context, in jethttp.Input) jethttp.Reply {
	var v credentials
	if in.Method != "POST" || in.Subject != "" || len(in.Body) > 32<<10 || in.Decode(&v) != nil {
		return jethttp.Problem(400, "invalid_request", nil)
	}
	v.Username = canonical(v.Username)
	if !usernamePattern.MatchString(v.Username) {
		return jethttp.Problem(401, "unauthorized", nil)
	}
	if !s.attempts.begin(v.Username, s.now()) {
		return jethttp.Problem(429, "too_many_attempts", nil)
	}
	defer s.attempts.end()
	token, expires, err := s.signIn(ctx, v, [32]byte{}, "API", apiKey)
	if err != nil {
		var problem *sessionProblem
		switch {
		case errors.As(err, &problem):
			return jethttp.Problem(problem.Status, problem.Code, nil)
		case errors.Is(err, ErrInvalid), errors.Is(err, ErrConflict):
			return jethttp.Problem(401, "unauthorized", nil)
		default:
			return jethttp.Problem(503, "unavailable", nil)
		}
	}
	return jethttp.JSON(200, struct {
		Token   string    `json:"access_token"`
		Expires time.Time `json:"expires_at"`
	}{token, expires.UTC()})
}

// ResolveBearer resumes a session issued by LoginAPI. Use it as the JetHTTP
// ResolveBearer callback. Invalid sessions yield no claims. Store failures
// remain distinguishable from a sign-in failure.
func (s *Sessions) ResolveBearer(ctx context.Context, token string) (jethttp.Claims, error) {
	if err := ctx.Err(); err != nil {
		return jethttp.Claims{}, err
	}
	if !ValidTokenFormat(token) {
		return jethttp.Claims{}, nil
	}
	now := s.now()
	a, err := s.store.resume(ctx, apiKey(token), now, now.Add(s.options.IdleTimeout))
	if errors.Is(err, ErrInvalid) {
		return jethttp.Claims{}, nil
	}
	if err != nil {
		return jethttp.Claims{}, err
	}
	if err := ctx.Err(); err != nil {
		return jethttp.Claims{}, err
	}
	i, err := s.identity(a)
	if err != nil {
		return jethttp.Claims{}, nil
	}
	return jethttp.Claims{Subject: i.Username, Roles: i.Roles, Permissions: i.Permissions}, nil
}

// RevokeAPI ends only this API session. Unknown or expired tokens are harmless.
func (s *Sessions) RevokeAPI(ctx context.Context, token string) error {
	if !ValidTokenFormat(token) {
		return nil
	}
	name, err := s.store.revoke(ctx, apiKey(token))
	if err == nil && name != "" {
		s.record(ctx, name, "signed_out")
	}
	return err
}
