package distributed

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"shanraq.com/internal/sqltest"
)

func TestRunRetriesPanicThenDrains(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := sqltest.Open(t,
			begin, cursor, event, rollback,
			begin, cursor, event, advance, commit,
			begin, sqltest.Step{SQL: cursor.SQL, Row: []driver.Value{int64(6)}}, sqltest.Step{SQL: event.SQL}, commit)
		sub := Subscription{db, "orders", "worker"}
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		calls := 0
		err := sub.Run(ctx, Options{}, func(ctx context.Context, _ *sql.Tx, e Event) error {
			calls++
			if _, ok := ctx.Deadline(); !ok || e.Sequence != 6 {
				t.Fatal("wrong event or missing deadline")
			}
			if calls == 1 {
				panic("temporary failure")
			}
			if time.Since(start) != 250*time.Millisecond {
				t.Fatal("unexpected retry delay")
			}
			return nil
		})
		if !errors.Is(err, context.DeadlineExceeded) || calls != 2 || time.Since(start) != time.Second {
			t.Fatal(err, calls)
		}
	})
}

func TestWatchReconnectsAndDiscardsSessions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		listen := sqltest.Step{SQL: "LISTEN " + notificationChannel("orders")}
		pool := sqltest.Open(t, listen, listen)
		sub := Subscription{topic: "orders"}
		start := time.Now()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		wake := make(chan struct{}, 1)
		calls := 0
		wait := func(ctx context.Context, raw any) error {
			calls++
			if raw == nil || len(wake) != 1 {
				t.Fatal("missing listener or wakeup")
			}
			if calls == 1 {
				<-wake
				return errors.New("connection lost")
			}
			if time.Since(start) != 250*time.Millisecond {
				t.Fatal("unexpected reconnect delay")
			}
			if calls == 3 {
				cancel()
			}
			return nil
		}
		sub.watch(ctx, Options{ListenDB: pool, Wait: wait}, wake)
		if calls != 3 || pool.Stats().OpenConnections != 0 {
			t.Fatal(calls, pool.Stats())
		}
	})
}

func TestRunJoinsListenerOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	sub := Subscription{db: sqltest.Open(t)}
	handle := func(context.Context, *sql.Tx, Event) error { return nil }
	if err := sub.Run(ctx, Options{Poll: -1}, handle); err != ErrInvalid {
		t.Fatal(err)
	}
	opts := Options{ListenDB: sqltest.Open(t), Wait: func(context.Context, any) error { return nil }}
	if err := sub.Run(ctx, opts, handle); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var missing *Subscription
	if err := missing.Run(ctx, opts, handle); err != ErrInvalid {
		t.Fatal(err)
	}
	if _, err := missing.Next(ctx, handle); err != ErrInvalid {
		t.Fatal(err)
	}
	if _, err := missing.Lag(ctx); err != ErrInvalid {
		t.Fatal(err)
	}
}
