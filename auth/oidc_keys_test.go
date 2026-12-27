package auth

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOpenIDDirectoryRotation(t *testing.T) {
	base, key := testProvider(t)
	now := base.now()
	base.now = func() time.Time { return now }
	cfg := base.config
	cfg.Users = nil
	cfg.JWKSURI = "https://identity.example/keys"
	var resolved atomic.Int32
	cfg.ResolveSubject = func(ctx context.Context, sub string) (string, error) {
		resolved.Add(1)
		if sub != "Correct-Case" {
			return "", ErrInvalid
		}
		return "sam", nil
	}
	o, err := base.Sessions.openID(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Users = map[string]string{"sub1": "sam"}
	if cfg.Validate() == nil {
		t.Fatal("accepted ambiguous resolver")
	}
	cfg.Users = nil
	cfg.JWKSURI = "http://identity.example/keys"
	if cfg.Validate() == nil {
		t.Fatal("accepted plaintext discovery")
	}
	var calls atomic.Int32
	current := "first"
	o.remote.fetch = func(ctx context.Context, url, form string) ([]byte, error) {
		calls.Add(1)
		if url != "https://identity.example/keys" || form != "" || current == "" {
			return nil, ErrInvalid
		}
		return json.Marshal(map[string]any{"keys": []any{map[string]string{"kid": current, "kty": "RSA", "e": "AQAB", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes())}}})
	}
	verify := func(kid, sub string) error {
		claims := map[string]any{"iss": cfg.Issuer, "sub": sub, "aud": cfg.ClientID, "nonce": "nonce", "iat": now.Unix(), "exp": now.Unix() + 120}
		raw := tokenFixture(t, key, map[string]any{"kid": kid, "alg": "RS256"}, claims)
		_, err := o.verifyToken(t.Context(), raw, "nonce")
		return err
	}
	if verify("first", "Correct-Case") != nil || verify("second", "Correct-Case") == nil || resolved.Load() != 1 || calls.Load() != 1 {
		t.Fatal("initial key, throttle or early lookup")
	}
	now = now.Add(31 * time.Second)
	current = "second"
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			if o.remote.lookup(t.Context(), o, "second") == nil {
				t.Error("rotation failed")
			}
		})
	}
	wg.Wait()
	if calls.Load() != 2 || verify("first", "Correct-Case") == nil || verify("second", "Correct-Case") != nil || verify("second", "correct-case") == nil {
		t.Fatal("rotation, retirement or subject binding")
	}
	now = now.Add(6 * time.Minute)
	current = ""
	if verify("second", "Correct-Case") == nil || calls.Load() != 3 {
		t.Fatal("expired key used during outage")
	}
}

func TestOpenIDKeyFormats(t *testing.T) {
	_, key := testProvider(t)
	good := map[string]any{"kid": "a", "kty": "RSA", "alg": "RS256", "use": "sig", "key_ops": []string{"verify"}, "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": "AQAB"}
	encode := func(keys ...any) []byte {
		b, err := json.Marshal(map[string]any{"keys": keys})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if parseSigningKeys(encode(good, map[string]string{"kty": "EC", "kid": "b"}))["a"] == nil || parseSigningKeys(encode(good, good)) != nil {
		t.Fatal("mixed or duplicate keys")
	}
	for k, v := range map[string]any{"kid": "", "n": "AA", "e": "Ag", "key_ops": []string{"sign"}, "alg": "HS256", "use": "enc", "d": "private"} {
		bad := maps.Clone(good)
		bad[k] = v
		if parseSigningKeys(encode(bad)) != nil {
			t.Errorf("accepted %s", k)
		}
	}
	msg := "HTTP/1.1 200 OK\r\nContent-Type: application/jwk-set+json\r\nContent-Length: 2\r\n\r\n{}"
	if _, err := providerResponse(strings.NewReader(msg), true); err != nil {
		t.Fatal(err)
	}
	if _, err := providerResponse(strings.NewReader(msg), false); err == nil {
		t.Fatal("accepted key set as token response")
	}
}
