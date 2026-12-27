package auth

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json/v2"
	"encoding/pem"
	"io"
	"maps"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com/jethttp/web"
)

func testProvider(t *testing.T) (*openID, *rsa.PrivateKey) {
	t.Helper()
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	c := OpenIDConfig{
		Issuer: "https://issuer.test", AuthorizationEndpoint: "https://issuer.test/login", TokenEndpoint: "https://issuer.test/token",
		ClientID: "desk", ClientSecret: "private", RedirectURI: "https://example.test" + callbackPath,
		Keys:  map[string]string{"key": string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: key}))},
		Users: map[string]string{"sub1": "sam"},
	}
	s, err := NewSessions(NewMemoryStore(), SessionOptions{SecurityKey: bytes.Repeat([]byte{1}, 32)})
	if err != nil {
		t.Fatal(err)
	}
	o, err := s.openID(c)
	if err != nil {
		t.Fatal(err)
	}
	c.Users["sub1"] = "other"
	if o.config.Users["sub1"] != "sam" {
		t.Fatal("mutable bindings")
	}
	for _, change := range []func(*OpenIDConfig){
		func(v *OpenIDConfig) { v.TokenEndpoint = "http://issuer.test" },
		func(v *OpenIDConfig) { v.RedirectURI += "?return=other" },
		func(v *OpenIDConfig) { v.AuthorizationEndpoint = "https://o@issuer.test" },
		func(v *OpenIDConfig) { v.ClientSecret = "" },
		func(v *OpenIDConfig) { v.Keys = map[string]string{"key": "not a key"} },
		func(v *OpenIDConfig) { v.Users = nil },
	} {
		v := c
		change(&v)
		if _, err = s.openID(v); err == nil {
			t.Fatal("unsafe provider configuration")
		}
	}
	return o, private
}

func tokenFixture(t *testing.T, key *rsa.PrivateKey, h, c map[string]any) []byte {
	t.Helper()
	encode := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(b)
	}
	data := encode(h) + "." + encode(c)
	digest := sha256.Sum256([]byte(data))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return []byte(`{"access_token":"opaque","token_type":"Bearer","id_token":"` + data + "." + base64.RawURLEncoding.EncodeToString(sig) + `"}`)
}

func tokenResponse(r io.Reader) ([]byte, error) { return providerResponse(r, false) }
func TestOpenIDToken(t *testing.T) {
	o, key := testProvider(t)
	now := o.now().Unix()
	h := map[string]any{"alg": "RS256", "kid": "key"}
	c := map[string]any{"iss": o.config.Issuer, "sub": "sub1", "aud": []string{"desk"}, "iat": now, "exp": now + 300, "nonce": "expected", "azp": "desk"}
	good := tokenFixture(t, key, h, c)
	if user, err := o.verifyToken(t.Context(), good, "expected"); err != nil || user != "sam" {
		t.Fatal("valid identity rejected")
	}
	good[len(good)-8] ^= 1
	if _, err := o.verifyToken(t.Context(), good, "expected"); err == nil {
		t.Fatal("modified token accepted")
	}
	for field, value := range map[string]any{"iss": "https://other.test", "aud": []string{"desk", "other"}, "nonce": "wrong", "sub": "SUB1", "azp": "other", "iat": now - 500, "nbf": now + 120, "exp": now, "at_hash": "wrong"} {
		claims := maps.Clone(c)
		claims[field] = value
		if _, err := o.verifyToken(t.Context(), tokenFixture(t, key, h, claims), "expected"); err == nil {
			t.Errorf("accepted invalid %s", field)
		}
	}
	for field, value := range map[string]any{"alg": "none", "kid": "unknown", "crit": []string{"custom"}, "jku": "https://other.test/keys"} {
		header := maps.Clone(h)
		header[field] = value
		if _, err := o.verifyToken(t.Context(), tokenFixture(t, key, header, c), "expected"); err == nil {
			t.Errorf("accepted header %s", field)
		}
	}
}

func TestOpenIDLogin(t *testing.T) {
	o, key := testProvider(t)
	now := time.Now()
	o.now = func() time.Time { return now }
	secret := bytes.Repeat([]byte{7}, 20)
	a := account{Username: "sam", Factor: o.seal("totp:sam", secret), Revision: 1, Access: Access{Permissions: []string{"read"}}}
	if err := o.store.create(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	var routes web.Routes
	o.Register(&routes)
	h := o.handler(routes.Compile())
	call := func(method, path, cookie, body string, want int) *web.Response {
		t.Helper()
		r := sessionRequest(t, method, "https://example.test"+path, []byte(body))
		r.Header.Set("Origin", "https://example.test")
		r.Header.Set("Content-Type", "application/json")
		if body != "unmarked" {
			r.Header.Set("X-Shanraq-Request", "1")
		}
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		w := web.NewResponse("test")
		h(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s status %d want %d", path, w.Code, want)
		}
		return w
	}
	cookie := func(w *web.Response, name string) string {
		for _, v := range w.Header().Values("Set-Cookie") {
			if strings.HasPrefix(v, name+"=") && strings.Contains(v, "Secure; HttpOnly; SameSite=Lax") {
				pair, _, _ := strings.Cut(v, ";")
				return pair
			}
		}
		t.Fatal("missing secure cookie")
		return ""
	}
	const start = "/auth/oidc/start"
	const finish = "/auth/oidc/finish"
	call("POST", start, "", "unmarked", 403)
	r := sessionRequest(t, "POST", "https://other.test"+start, nil)
	w := web.NewResponse("test")
	h(w, r)
	if w.Code != 403 {
		t.Fatal("cross-origin start")
	}
	if call("GET", "/auth/me", "", "", 401).Header().Get("X-Shanraq-SSO") != "1" {
		t.Fatal("missing capability")
	}
	var used int
	begin := func() (string, string) {
		t.Helper()
		w := call("POST", start, "", "{}", 200)
		var data map[string]string
		if json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatal("bad login link")
		}
		u, err := url.Parse(data["url"])
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		if u.Host != "issuer.test" || q.Get("scope") != "openid" || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Has("client_secret") || q.Has("code_verifier") {
			t.Fatal("authorization request")
		}
		o.exchange = func(_ context.Context, c OpenIDConfig, code, verifier string) ([]byte, error) {
			used++
			hash := sha256.Sum256([]byte(verifier))
			if code != "abc" || q.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(hash[:]) {
				t.Fatal("wrong PKCE")
			}
			return tokenFixture(t, key, map[string]any{"alg": "RS256", "kid": "key"}, map[string]any{"iss": c.Issuer, "sub": "sub1", "nonce": q.Get("nonce"), "aud": c.ClientID, "iat": now.Unix(), "exp": now.Unix() + 90, "roles": []string{"owner"}}), nil
		}
		return callbackPath + "?code=abc&state=" + q.Get("state"), cookie(w, flowCookie)
	}
	callback := func(path, k, result string) *web.Response {
		w := call("GET", path, k, "", 303)
		if w.Header().Get("Location") != "/#sso-"+result || w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Fatal("invalid redirect")
		}
		return w
	}
	for _, suffix := range []string{"x", "&error=denied", "&state=x", "&code=b", "&iss=bad"} {
		path, k := begin()
		callback(path+suffix, k, "failed")
	}
	path, k := begin()
	callback(path, "", "failed")
	now = now.Add(flowTTL)
	callback(path, k, "failed")
	if used != 0 {
		t.Fatal("unbound exchange")
	}
	challenge := func() string {
		path, k := begin()
		challenge := cookie(callback(path, k, "mfa"), flowCookie)
		if k == challenge {
			t.Fatal("no rotation")
		}
		callback(path, k, "failed")
		return challenge
	}
	otp := `{"code":"` + totp(secret, now.Unix()/30) + `"}`
	pending := challenge()
	call("POST", "/auth/oidc/cancel", pending, "{}", 204)
	call("POST", finish, pending, otp, 401)
	pending = challenge()
	call("POST", finish, pending, `{"code":"bad"}`, 401)
	call("POST", finish, pending, otp, 401)
	pending = challenge()
	session := cookie(call("POST", finish, pending, otp, 204), cookieName)
	call("POST", finish, pending, otp, 401)
	me := call("GET", "/auth/me", session, "", 200)
	if !bytes.Contains(me.Body.Bytes(), []byte("read")) || bytes.Contains(me.Body.Bytes(), []byte("owner")) {
		t.Fatal("unexpected grants")
	}
	pending = challenge()
	// Changing a member invalidates both the session and pending second factor.
	a.Permissions = []string{"write"}
	if err := o.store.replace(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	call("POST", finish, pending, otp, 401)
	call("GET", "/auth/me", session, "", 401)
	for _, disabled := range []bool{true, false} {
		a, err := o.store.load(t.Context(), "sam")
		if err != nil {
			t.Fatal(err)
		}
		a.Disabled = disabled
		if !disabled {
			a.Factor = ""
		}
		if err := o.store.replace(t.Context(), a); err != nil {
			t.Fatal(err)
		}
		path, k = begin()
		callback(path, k, "failed")
	}
}

func TestOpenIDFlowLimit(t *testing.T) {
	now := time.Now()
	o := openID{Sessions: &Sessions{now: func() time.Time { return now }}, pending: map[[32]byte]loginFlow{}}
	add := func() bool { return o.put(web.NewResponse("test"), loginFlow{expires: now.Add(flowTTL)}) }
	for range 256 {
		if !add() {
			t.Fatal("early rejection")
		}
	}
	if add() {
		t.Fatal("unbounded pending logins")
	}
	now = now.Add(flowTTL)
	if !add() || len(o.pending) != 1 {
		t.Fatal("expired challenges kept capacity")
	}
}

func TestOpenIDOneUse(t *testing.T) {
	o := openID{Sessions: &Sessions{now: time.Now}, pending: map[[32]byte]loginFlow{}}
	secret := flowSecret()
	o.pending[cookieKey(secret)] = loginFlow{expires: time.Now().Add(time.Minute)}
	r := sessionRequest(t, "GET", "https://example.test/", nil)
	r.Header.Set("Cookie", flowCookie+"="+secret)
	var wins atomic.Int32
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			if _, ok := o.take(r); ok {
				wins.Add(1)
			}
		})
	}
	group.Wait()
	if wins.Load() != 1 {
		t.Fatal("flow replay")
	}
}

func TestOpenIDResponse(t *testing.T) {
	const prefix = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n"
	for _, msg := range []string{"Content-Length: 2\r\n\r\n{}", "Transfer-Encoding: chunked\r\n\r\n1\r\n{\r\n1\r\n}\r\n0\r\n\r\n"} {
		if b, err := tokenResponse(strings.NewReader(prefix + msg)); err != nil || string(b) != "{}" {
			t.Fatal(err)
		}
	}
	for _, msg := range []string{"Content-Length: 2\r\n\r\n{", "Content-Length: 99999\r\n\r\n", "Transfer-Encoding: chunked\r\nContent-Length: 2\r\n\r\n{}", "Transfer-Encoding: chunked\r\n\r\n2\r\n{}\r\n", "Transfer-Encoding: chunked\r\n\r\nFFFFFFFF\r\n"} {
		if _, err := tokenResponse(strings.NewReader(prefix + msg)); err == nil {
			t.Fatal("invalid framing")
		}
	}
}
