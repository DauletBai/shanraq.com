package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"maps"
	"net/url"
	"strings"
	"sync"
	"time"

	"shanraq.com/jethttp/web"
)

// OpenIDConfig describes one trusted issuer for one HTTPS origin. Keys maps
// provider key IDs to PEM PUBLIC KEY blocks. Users maps exact, case-sensitive
// subject IDs to existing local usernames. Alternatively set JWKSURI for key
// rotation and ResolveSubject for trusted directory lookup. Never populate
// configuration from request data.
type OpenIDConfig struct {
	Issuer                string                                        `json:"issuer"`
	AuthorizationEndpoint string                                        `json:"authorization_endpoint"`
	TokenEndpoint         string                                        `json:"token_endpoint"`
	ClientID              string                                        `json:"client_id"`
	ClientSecret          string                                        `json:"client_secret"`
	RedirectURI           string                                        `json:"redirect_uri"`
	JWKSURI               string                                        `json:"jwks_uri,omitempty"`
	ResolveSubject        func(context.Context, string) (string, error) `json:"-"`
	Keys                  map[string]string                             `json:"keys"`
	Users                 map[string]string                             `json:"users"`
}

const flowCookie = "__Host-shanraq-oidc"
const callbackPath = "/auth/oidc/callback"
const flowTTL = 5 * time.Minute

var badProvider = errors.New("auth: invalid OpenID configuration")

type loginFlow struct {
	expires                time.Time
	state, nonce, verifier string
	user                   string
	revision               int64
}

type openID struct {
	*Sessions
	config   OpenIDConfig
	keys     map[string]*rsa.PublicKey
	remote   *providerKeys
	host     string
	exchange func(context.Context, OpenIDConfig, string, string) ([]byte, error)
	mu       sync.Mutex
	pending  map[[32]byte]loginFlow
}

// WithOpenID adds an optional authorization code login to a browser handler.
// Use a single process per workspace. Flow state is transient. Local MFA is
// mandatory and only the local account grants permissions.
func (s *Sessions) WithOpenID(c OpenIDConfig, next web.Handler) (web.Handler, error) {
	if next == nil {
		return nil, badProvider
	}
	o, err := s.openID(c)
	if err != nil {
		return nil, err
	}
	return o.handler(next), nil
}

func (s *Sessions) openID(c OpenIDConfig) (*openID, error) {
	if s == nil || s.cipher == nil {
		return nil, badProvider
	}
	o, err := newProvider(c)
	if err != nil {
		return nil, err
	}
	o.Sessions = s
	return o, nil
}

// Validate checks the provider configuration without contacting the issuer.
func (c OpenIDConfig) Validate() error {
	_, err := newProvider(c)
	return err
}

func newProvider(c OpenIDConfig) (*openID, error) {
	if strings.TrimSpace(c.ClientID) == "" || strings.TrimSpace(c.ClientSecret) == "" || (len(c.Keys) == 0) == (c.JWKSURI == "") || (len(c.Users) == 0) == (c.ResolveSubject == nil) {
		return nil, badProvider
	}
	o := &openID{keys: make(map[string]*rsa.PublicKey), pending: make(map[[32]byte]loginFlow), exchange: exchangeCode}
	endpoints := []string{c.Issuer, c.AuthorizationEndpoint, c.TokenEndpoint, c.RedirectURI}
	if c.JWKSURI != "" {
		endpoints = append(endpoints, c.JWKSURI)
		o.remote = &providerKeys{fetch: providerRequest}
	}
	for _, raw := range endpoints {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#\\") || u.String() != raw {
			return nil, badProvider
		}
		if raw == c.RedirectURI {
			if u.EscapedPath() != callbackPath {
				return nil, badProvider
			}
			o.host = u.Host
		}
	}
	for kid, data := range c.Keys {
		block, rest := pem.Decode([]byte(data))
		if kid == "" || block == nil || block.Type != "PUBLIC KEY" || strings.TrimSpace(string(rest)) != "" {
			return nil, badProvider
		}
		key, err := x509.ParsePKIXPublicKey(block.Bytes)
		pub, ok := key.(*rsa.PublicKey)
		if err != nil || !ok || pub.N.BitLen() < 2048 || pub.N.BitLen() > 8192 || pub.E < 3 {
			return nil, badProvider
		}
		o.keys[kid] = pub
	}
	for sub, user := range c.Users {
		if !ValidOpenIDSubject(sub) || canonical(user) != user || !usernamePattern.MatchString(user) {
			return nil, badProvider
		}
	}
	c.Keys = nil
	c.Users = maps.Clone(c.Users)
	o.config = c
	return o, nil
}

// ValidOpenIDSubject checks the supported case-sensitive ASCII subject format.
func ValidOpenIDSubject(sub string) bool {
	if len(sub) == 0 || len(sub) > 255 {
		return false
	}
	for _, r := range sub {
		if r < 32 || r > 126 {
			return false
		}
	}
	return true
}

func (o *openID) handler(next web.Handler) web.Handler {
	routes := o.guard(func(w *web.Response, r *web.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		switch {
		case r.Method == "POST" && r.URL.Path == "/auth/oidc/start":
			o.start(w, r)
		case r.Method == "GET" && r.URL.Path == callbackPath:
			o.callback(w, r)
		case r.Method == "POST" && r.URL.Path == "/auth/oidc/finish":
			o.finish(w, r)
		case r.Method == "POST" && r.URL.Path == "/auth/oidc/cancel":
			o.take(r)
			clearFlow(w)
			w.WriteHeader(204)
		default:
			reject(w, r, 404, "not_found")
		}
	})
	return func(w *web.Response, r *web.Request) {
		if strings.HasPrefix(r.URL.Path, "/auth/oidc/") {
			if r.Host != o.host {
				reject(w, r, 403, "forbidden")
				return
			}
			routes(w, r)
			return
		}
		if r.Host == o.host && r.URL.Path == "/auth/me" {
			w.Header().Set("X-Shanraq-SSO", "1")
		}
		next(w, r)
	}
}

func flowSecret() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// Consume before making any network or store calls. A callback or factor
// submission can run only once, including concurrent requests.
func (o *openID) take(r *web.Request) (loginFlow, bool) {
	key, ok := tokenDigest(r, flowCookie)
	if !ok {
		return loginFlow{}, false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	f, ok := o.pending[key]
	delete(o.pending, key)
	return f, ok && o.now().Before(f.expires)
}

func (o *openID) put(w *web.Response, f loginFlow) bool {
	secret := flowSecret()
	o.mu.Lock()
	defer o.mu.Unlock()
	now := o.now()
	if !now.Before(f.expires) {
		return false
	}
	if len(o.pending) >= 256 {
		for key, v := range o.pending {
			if !now.Before(v.expires) {
				delete(o.pending, key)
			}
		}
		if len(o.pending) >= 256 {
			return false
		}
	}
	o.pending[cookieKey(secret)] = f
	w.Header().Add("Set-Cookie", flowCookie+"="+secret+"; Path=/; Secure; HttpOnly; SameSite=Lax; Max-Age=300")
	return true
}

func clearFlow(w *web.Response) {
	w.Header().Add("Set-Cookie", flowCookie+"=; Path=/; Secure; HttpOnly; SameSite=Lax; Max-Age=0")
}

func (o *openID) start(w *web.Response, r *web.Request) {
	o.take(r)
	f := loginFlow{expires: o.now().Add(flowTTL), state: flowSecret(), nonce: flowSecret(), verifier: flowSecret()}
	if !o.put(w, f) {
		reject(w, r, 429, "too_many_attempts")
		return
	}
	hash := sha256.Sum256([]byte(f.verifier))
	q := url.Values{
		"response_type":         {"code"},
		"scope":                 {"openid"},
		"client_id":             {o.config.ClientID},
		"redirect_uri":          {o.config.RedirectURI},
		"state":                 {f.state},
		"nonce":                 {f.nonce},
		"code_challenge_method": {"S256"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(hash[:])},
	}
	web.JSON(w, 200, map[string]string{"url": o.config.AuthorizationEndpoint + "?" + q.Encode()})
}

func (o *openID) callback(w *web.Response, r *web.Request) {
	fail := func() {
		clearFlow(w)
		web.Redirect(w, "/#sso-failed", 303)
	}
	f, ok := o.take(r)
	q, err := url.ParseQuery(r.URL.RawQuery)
	if !ok || f.state == "" || err != nil ||
		len(q["state"]) != 1 || q.Get("state") != f.state ||
		len(q["code"]) != 1 || q.Get("code") == "" || len(q.Get("code")) > 4096 ||
		q.Has("error") || (q.Has("iss") && (len(q["iss"]) != 1 || q.Get("iss") != o.config.Issuer)) {
		fail()
		return
	}
	raw, err := o.exchange(r.Context(), o.config, q.Get("code"), f.verifier)
	if err != nil {
		fail()
		return
	}
	name, err := o.verifyToken(r.Context(), raw, f.nonce)
	if err != nil {
		fail()
		return
	}
	a, err := o.store.load(r.Context(), name)
	if err != nil || a.Disabled || a.Factor == "" || !o.put(w, loginFlow{user: name, revision: a.Revision, expires: f.expires}) {
		fail()
		return
	}
	web.Redirect(w, "/#sso-mfa", 303)
}

func (o *openID) finish(w *web.Response, r *web.Request) {
	f, ok := o.take(r)
	clearFlow(w)
	if !ok || f.user == "" {
		authError(w, r, ErrInvalid)
		return
	}
	in, err := decode[struct {
		Code string `json:"code"`
	}](r, 256)
	if err != nil {
		authError(w, r, err)
		return
	}
	if !o.attempts.begin(f.user, o.now()) {
		reject(w, r, 429, "too_many_attempts")
		return
	}
	defer o.attempts.end()
	ctx := r.Context()
	a, err := o.store.load(ctx, f.user)
	if err != nil || a.Disabled || a.Factor == "" || a.Revision != f.revision {
		authError(w, r, ErrInvalid)
		return
	}
	if err = o.verifyFactor(ctx, a, in.Code); err != nil {
		o.record(ctx, a.Username, "mfa_failed")
		authError(w, r, err)
		return
	}
	previous, _ := cookieDigest(r)
	token, expires, err := o.startSession(ctx, a, previous, deviceLabel(r.Header.Get("User-Agent")), cookieKey)
	if err != nil {
		authError(w, r, err)
		return
	}
	setCookie(w, token, expires)
}
