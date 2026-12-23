package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBearer(t *testing.T) {
	token := strings.Repeat("A", 43)
	p := Principal{Subject: "sam", Permissions: []string{"read", "write"}, Expires: time.Now().Add(time.Hour)}
	var failure error
	calls := 0
	lookup := func(ctx context.Context, d [32]byte) (Principal, error) {
		calls++
		if d != sha256.Sum256([]byte(token)) {
			t.Fatal("wrong token digest")
		}
		return p, failure
	}
	grants := []string{"read", "write"}
	check := Bearer(lookup, grants...)
	grants[1] = "read"
	ctx := t.Context()
	if s, ok := check(ctx, token); !ok || s != "sam" {
		t.Fatal("denied")
	}
	deny := func(ctx context.Context, tok string) {
		t.Helper()
		if s, ok := check(ctx, tok); ok || s != "" {
			t.Fatal("unexpected grant")
		}
	}
	deny(ctx, "bad")
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	deny(canceled, token)
	if calls != 1 {
		t.Fatal("lookup for invalid credentials or canceled context")
	}
	failure = errors.New("storage error")
	deny(ctx, token)
	failure = nil
	p.Permissions = p.Permissions[:1]
	deny(ctx, token)
	p.Permissions = append(p.Permissions, "write")
	p.Subject = " "
	deny(ctx, token)
	p.Subject = "sam"
	p.Expires = time.Now()
	deny(ctx, token)
}
