// Copied into the disposable PostgreSQL test application with its registered driver.
package main

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"shanraq.com/auth"
)

func TestPostgresTokenLifecycle(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("pgx", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tokens := auth.Tokens{DB: db}
	p := auth.Principal{Subject: "reader", Permissions: []string{"read"}, Expires: time.Now().Add(time.Hour)}
	issue := func(user string) string {
		t.Helper()
		principal := p
		principal.Subject = user
		key, err := tokens.Issue(ctx, principal)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	check := func(key, want string) {
		t.Helper()
		user, ok := auth.Bearer(tokens.Lookup, "read")(ctx, key)
		if user != want || ok != (want != "") {
			t.Fatalf("subject %q allowed=%t, want %q", user, ok, want)
		}
	}
	first, second, other := issue("reader"), issue("reader"), issue("reader2")
	check(first, "reader")
	if _, ok := auth.Bearer(tokens.Lookup, "read", "write")(ctx, first); ok {
		t.Fatal("unexpected write grant")
	}
	if err := tokens.Revoke(ctx, first); err != nil {
		t.Fatal(err)
	}
	check(first, "")
	check(second, "reader")
	if err := tokens.RevokeSubject(ctx, "reader"); err != nil {
		t.Fatal(err)
	}
	check(second, "")
	check(other, "reader2")
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := tokens.Issue(stopped, p); !errors.Is(err, context.Canceled) {
		t.Fatalf("issue: %v", err)
	}
	if _, err := tokens.Lookup(stopped, [32]byte{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("lookup: %v", err)
	}

	sessions, err := auth.NewSessions(auth.NewPostgresStore(db), auth.SessionOptions{Roles: map[string][]string{"editor": {"edit"}}})
	if err != nil {
		t.Fatal(err)
	}
	const name, pass = "pguser", "test user passphrase"
	if err := sessions.CreateUser(ctx, name, pass); err != nil {
		t.Fatal(err)
	}
	if err := sessions.CreateUser(ctx, name, pass); !errors.Is(err, auth.ErrUserExists) {
		t.Fatalf("duplicate: %v", err)
	}
	if err := sessions.SetAccess(ctx, name, auth.Access{Roles: []string{"editor"}, Permissions: []string{"read"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.PurgeEvents(ctx, time.Now().Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	if n, err := sessions.Prune(stopped); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("prune: %d %v", n, err)
	}
	if n, err := sessions.PurgeEvents(stopped, time.Now()); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("purge: %d %v", n, err)
	}
	if err := sessions.RevokeAPI(ctx, other); err != nil {
		t.Fatal(err)
	}
	check(other, "reader2")
	if err := sessions.SetDisabled(stopped, name, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("disable: %v", err)
	}
}
