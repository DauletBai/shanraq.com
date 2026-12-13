package distributed

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"testing"
	"time"
)

func TestConfiguration(t *testing.T) {
	ctx := t.Context()
	db := new(sql.DB)
	wait := func(context.Context, any) error { return nil }
	for _, o := range []Options{{Poll: -1}, {Timeout: -1}, {Wait: wait}, {ListenDB: db}, {Wait: wait, ListenDB: db}} {
		if o.validate(db) != ErrInvalid {
			t.Fatal(o)
		}
	}
	if err := (Options{ListenDB: new(sql.DB), Wait: wait}).validate(db); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", "a b", "a/b", "x\x00y"} {
		if _, err := Subscribe(ctx, db, key, "worker", Earliest); err != ErrInvalid {
			t.Fatal(key, err)
		}
		if _, err := TryRun(ctx, db, key, func(*sql.Tx) error { return nil }); err != ErrInvalid {
			t.Fatal(key, err)
		}
	}
	if _, err := Once(ctx, db, "orders", "", 1, func(*sql.Tx) error { return nil }); err != ErrInvalid {
		t.Fatal(err)
	}
	if _, err := Publish(ctx, nil, "orders", 1); err != ErrInvalid {
		t.Fatal(err)
	}
	if _, err := Prune(ctx, db, "orders", 0, 0); err != ErrInvalid {
		t.Fatal(err)
	}
	if _, err := Subscribe(ctx, db, "orders", "worker", Start(3)); err != ErrInvalid {
		t.Fatal(err)
	}
	if err := Forward(nil)(ctx, nil, Event{}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestNotificationAndRetry(t *testing.T) {
	a, b := notificationChannel("demo.1"), notificationChannel("demo.2")
	if a == b || a != notificationChannel("demo.1") || !regexp.MustCompile(`^shanraq_[a-f0-9]{32}$`).MatchString(a) {
		t.Fatal(a, b)
	}
	d := nextDelay(0)
	if d != 250*time.Millisecond || nextDelay(d) != 500*time.Millisecond {
		t.Fatal(d)
	}
	for range 20 {
		d = nextDelay(d)
	}
	if d != 30*time.Second {
		t.Fatal(d)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	pause(ctx, time.Hour, nil)
}
