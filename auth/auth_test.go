package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPassword(t *testing.T) {
	a, err := HashPassword("sample passphrase")
	if err != nil {
		t.Fatal(err)
	}
	b, err := HashPassword("sample passphrase")
	if err != nil || a == b || !VerifyPassword(a, "sample passphrase") || VerifyPassword(a, "wrong") || VerifyPassword("bad", "wrong") {
		t.Fatal("password validation failed")
	}
}

func TestPermissions(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, tc := range []struct {
		token  string
		expiry time.Duration
		grants []string
		err    error
		status int
	}{
		{"", time.Hour, nil, nil, 401},
		{token, time.Hour, nil, ErrInvalid, 401},
		{token, time.Hour, nil, errors.New("unavailable"), 500},
		{token, -time.Hour, nil, nil, 401},
		{token, time.Hour, []string{"read"}, nil, 403},
		{token, time.Hour, []string{"read", "write"}, nil, 204},
	} {
		lookup := func(ctx context.Context, d [32]byte) (Principal, error) {
			if d != sha256.Sum256([]byte(token)) {
				t.Fatal("digest mismatch")
			}
			return Principal{"user", tc.grants, time.Now().Add(tc.expiry)}, tc.err
		}
		h := Require(lookup, "read", "write")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if id, ok := Subject(r.Context()); !ok || id != "user" {
				t.Error(id)
			}
			w.WriteHeader(204)
		}))
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("got %d, want %d", w.Code, tc.status)
		}
	}
}
