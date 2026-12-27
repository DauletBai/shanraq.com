package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"shanraq.com/jethttp"
	"shanraq.com/jethttp/web"
)

const cookieName = "__Host-shanraq"

type sessionKey struct{}
type requestSession struct {
	identity Identity
	revision int64
}

// Current returns a copy of the authenticated browser or API user's effective access.
func Current(ctx context.Context) (Identity, bool) {
	state, ok := ctx.Value(sessionKey{}).(requestSession)
	if !ok {
		c, found := jethttp.CurrentClaims(ctx)
		return Identity{Username: c.Subject, Access: Access{Roles: c.Roles, Permissions: c.Permissions}}, found
	}
	i := state.identity
	i.Roles = slices.Clone(i.Roles)
	i.Permissions = slices.Clone(i.Permissions)
	return i, ok
}

// Register installs the JSON session endpoints under /auth.
func (s *Sessions) Register(mux *web.Routes) {
	mux.Handle("GET /auth/security", s.Require()(func(w *web.Response, r *web.Request) {
		data, err := s.overview(r)
		if err != nil {
			authError(w, r, err)
			return
		}
		web.JSON(w, 200, data)
	}))
	mux.Handle("DELETE /auth/devices/{id}", s.Require()(s.disconnect))
	if s.cipher != nil {
		mux.Handle("POST /auth/mfa/start", s.Require()(s.beginMFA))
		mux.Handle("POST /auth/mfa/confirm", s.Require()(s.confirmMFA))
		mux.Handle("POST /auth/mfa/disable", s.Require()(s.disableMFA))
		mux.Handle("POST /auth/mfa/recover", s.guard(s.recoverMFA))
	}
	if s.options.SendMail != nil {
		mux.Handle("POST /auth/email/start", s.Require()(s.beginEmail))
		mux.Handle("POST /auth/email/confirm", s.Require()(s.confirmEmail))
		mux.Handle("POST /auth/forgot", s.guard(s.forgot))
		mux.Handle("POST /auth/reset", s.guard(s.reset))
	}
	if s.options.AllowRegistration {
		mux.Handle("POST /auth/register", s.guard(s.register))
	}
	mux.Handle("POST /auth/login", s.guard(s.login))
	mux.Handle("POST /auth/logout", s.guard(s.logout))
	mux.Handle("POST /auth/logout-all", s.Require()(s.logoutAll))
	mux.Handle("POST /auth/password", s.Require()(s.password))
	mux.Handle("GET /auth/me", s.Require()(func(w *web.Response, r *web.Request) {
		i, _ := Current(r.Context())
		web.JSON(w, 200, i)
	}))
}

func (s *Sessions) guard(next web.Handler) web.Handler {
	return web.Handler(func(w *web.Response, r *web.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" {
			marker := r.Header.Values("X-Shanraq-Request")
			if len(marker) != 1 || marker[0] != "1" || !sameSite(r) {
				reject(w, r, 403, "forbidden")
				return
			}
		}
		next(w, r)
	})
}

func reject(w *web.Response, r *web.Request, status int, code string) {
	web.JSON(w, status, map[string]string{"error": code})
}

func authError(w *web.Response, r *web.Request, err error) {
	switch {
	case errors.Is(err, ErrInvalid):
		reject(w, r, 401, "unauthorized")
	case errors.Is(err, ErrConflict):
		reject(w, r, 409, "account_changed")
	case errors.Is(err, ErrUsername):
		reject(w, r, 422, "invalid_username")
	case errors.Is(err, ErrPassword):
		reject(w, r, 422, "invalid_password")
	case errors.Is(err, ErrUserExists):
		reject(w, r, 409, "username_taken")
	default:
		var problem *sessionProblem
		if errors.As(err, &problem) {
			reject(w, r, problem.Status, problem.Code)
		} else {
			reject(w, r, 500, "internal_error")
		}
	}
}

func cookieKey(token string) [32]byte { return sha256.Sum256([]byte(token)) }

func cookieDigest(r *web.Request) ([32]byte, bool) {
	return tokenDigest(r, cookieName)
}

func tokenDigest(r *web.Request, cookie string) ([32]byte, bool) {
	var secret string
	for _, line := range r.Header.Values("Cookie") {
		for pair := range strings.SplitSeq(line, ";") {
			name, v, ok := strings.Cut(strings.TrimSpace(pair), "=")
			if name != cookie {
				continue
			}
			if !ok || secret != "" || !ValidTokenFormat(v) {
				return [32]byte{}, false
			}
			secret = v
		}
	}
	if secret == "" {
		return [32]byte{}, false
	}
	return cookieKey(secret), true
}
func writeCookie(w *web.Response, secret string, expires time.Time) {
	value := cookieName + "=" + secret + "; Path=/; Secure; HttpOnly; SameSite=Lax; Expires=" + expires.UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT")
	if secret == "" {
		value += "; Max-Age=0"
	}
	w.Header().Add("Set-Cookie", value)
}

func setCookie(w *web.Response, secret string, expires time.Time) {
	writeCookie(w, secret, expires)
	w.WriteHeader(204)
}

// Require requires a session and every listed permission.
func (s *Sessions) Require(permissions ...string) func(web.Handler) web.Handler {
	return s.authorize(slices.Clone(permissions), nil)
}

// RequireRole requires membership in every listed role.
func (s *Sessions) RequireRole(role string, others ...string) func(web.Handler) web.Handler {
	return s.authorize(nil, append([]string{role}, others...))
}

func (s *Sessions) authorize(permissions, roles []string) func(web.Handler) web.Handler {
	return func(next web.Handler) web.Handler {
		return s.guard(web.Handler(func(w *web.Response, r *web.Request) {
			key, ok := cookieDigest(r)
			if !ok {
				authError(w, r, ErrInvalid)
				return
			}
			now := s.now()
			a, err := s.store.resume(r.Context(), key, now, now.Add(s.options.IdleTimeout))
			if err != nil {
				authError(w, r, err)
				return
			}
			i, err := s.identity(a)
			if err != nil {
				authError(w, r, err)
				return
			}
			for _, p := range permissions {
				if !i.Can(p) {
					reject(w, r, 403, "forbidden")
					return
				}
			}
			for _, role := range roles {
				if !i.HasRole(role) {
					reject(w, r, 403, "forbidden")
					return
				}
			}
			ctx := context.WithValue(r.Context(), subjectKey{}, i.Username)
			ctx = context.WithValue(ctx, sessionKey{}, requestSession{i, a.Revision})
			next(w, r.WithContext(ctx))
		}))
	}
}

// Bound both the number of tracked usernames and concurrent password work.
// Applications with multiple instances need a shared rate limiter as well.
type attemptLimiter struct {
	mu     sync.Mutex
	reset  time.Time
	counts map[string]int
	active int
}

func (l *attemptLimiter) begin(name string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !now.Before(l.reset) {
		l.counts = make(map[string]int)
		l.reset = now.Add(time.Minute)
	}
	count := l.counts[name]
	if l.active >= 4 || count >= 10 || count == 0 && len(l.counts) >= 4096 {
		return false
	}
	l.counts[name]++
	l.active++
	return true
}

func (l *attemptLimiter) end() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.active--
}

type credentials struct {
	Code     string `json:"code"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Sessions) credentials(w *web.Response, r *web.Request) (credentials, bool) {
	in, err := decode[credentials](r, 32<<10)
	if err != nil {
		authError(w, r, err)
		return credentials{}, false
	}
	in.Username = canonical(in.Username)
	if !usernamePattern.MatchString(in.Username) {
		authError(w, r, ErrUsername)
		return credentials{}, false
	}
	if !s.attempts.begin(in.Username, s.now()) {
		reject(w, r, 429, "too_many_attempts")
		return credentials{}, false
	}
	return in, true
}

func (s *Sessions) register(w *web.Response, r *web.Request) {
	in, ok := s.credentials(w, r)
	if !ok {
		return
	}
	defer s.attempts.end()
	if err := s.CreateUser(r.Context(), in.Username, in.Password); err != nil {
		authError(w, r, err)
		return
	}
	w.WriteHeader(201)
}

// Use the same password work factor even when the account does not exist.
const dummyHash = passwordPrefix + "AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func (s *Sessions) login(w *web.Response, r *web.Request) {
	in, ok := s.credentials(w, r)
	if !ok {
		return
	}
	defer s.attempts.end()
	previous, _ := cookieDigest(r)
	token, expires, err := s.signIn(r.Context(), in, previous, deviceLabel(r.Header.Get("User-Agent")), cookieKey)
	if err != nil {
		authError(w, r, err)
		return
	}
	setCookie(w, token, expires)
}

func (s *Sessions) logout(w *web.Response, r *web.Request) {
	if key, ok := cookieDigest(r); ok {
		name, err := s.store.revoke(r.Context(), key)
		if err != nil {
			authError(w, r, err)
			return
		}
		s.record(r.Context(), name, "signed_out")
	}
	setCookie(w, "", time.Time{})
}

func (s *Sessions) logoutAll(w *web.Response, r *web.Request) {
	name, _ := Subject(r.Context())
	if err := s.RevokeAll(r.Context(), name); err != nil {
		authError(w, r, err)
		return
	}
	setCookie(w, "", time.Time{})
}

func (s *Sessions) password(w *web.Response, r *web.Request) {
	in, err := decode[struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
		Code    string `json:"code"`
	}](r, 64<<10)
	if err != nil {
		authError(w, r, err)
		return
	}
	state := r.Context().Value(sessionKey{}).(requestSession)
	name := state.identity.Username
	if !s.attempts.begin(name, s.now()) {
		reject(w, r, 429, "too_many_attempts")
		return
	}
	defer s.attempts.end()
	a, err := s.store.load(r.Context(), name)
	if err != nil {
		authError(w, r, err)
		return
	}
	if a.Revision != state.revision || !VerifyPassword(a.Hash, in.Current) {
		authError(w, r, ErrInvalid)
		return
	}
	if err = s.verifyFactor(r.Context(), a, in.Code); err != nil {
		authError(w, r, err)
		return
	}
	if in.Current == in.New {
		authError(w, r, ErrPassword)
		return
	}
	a.Hash, err = passwordHash(in.New)
	if err == nil {
		err = s.update(r.Context(), a, "password_changed")
	}
	if err != nil {
		authError(w, r, err)
		return
	}
	setCookie(w, "", time.Time{})
}

// StreamAccess checks the browser cookie against current session state
// without extending idle expiry. It is suitable for repeated channel checks.
func (s *Sessions) StreamAccess(permissions ...string) func(*web.Request) bool {
	required := slices.Clone(permissions)
	return func(r *web.Request) bool {
		key, ok := cookieDigest(r)
		if !ok {
			return false
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		a, err := s.store.inspect(ctx, key, s.now())
		if err != nil {
			return false
		}
		i, err := s.identity(a)
		if err != nil {
			return false
		}
		for _, p := range required {
			if !i.Can(p) {
				return false
			}
		}
		return true
	}
}

// RequireMFA checks both permissions and enrollment on the current account
// revision. Enabling, recovering or disabling a factor revokes old sessions.
func (s *Sessions) RequireMFA(permissions ...string) func(web.Handler) web.Handler {
	return func(next web.Handler) web.Handler {
		return s.Require(permissions...)(func(w *web.Response, r *web.Request) {
			a, err := s.currentAccount(r)
			if err != nil {
				authError(w, r, err)
				return
			}
			if s.cipher == nil || a.Factor == "" {
				reject(w, r, 403, "mfa_required")
				return
			}
			next(w, r)
		})
	}
}
