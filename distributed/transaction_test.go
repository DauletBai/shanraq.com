package distributed

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"shanraq.com/internal/sqltest"
	"shanraq.com/postgres"
	"shanraq.com/realtime"
)

var (
	begin    = sqltest.Step{SQL: "BEGIN"}
	commit   = sqltest.Step{SQL: "COMMIT"}
	rollback = sqltest.Step{SQL: "ROLLBACK"}
)

func TestLockOwnership(t *testing.T) {
	failed := errors.New("commit failed")
	lock := sqltest.Step{SQL: "pg_try_advisory_xact_lock", Row: []driver.Value{true}}
	db := sqltest.Open(t,
		begin, sqltest.Step{SQL: lock.SQL, Row: []driver.Value{false}}, commit,
		begin, lock, sqltest.Step{SQL: "COMMIT", Err: failed},
		begin, lock, commit)
	calls := 0
	work := func(*sql.Tx) error { calls++; return nil }
	for i, want := range []error{nil, failed, nil} {
		ok, err := TryRun(t.Context(), db, "reports", work)
		if calls != i || ok != (i == 2) || !errors.Is(err, want) {
			t.Fatalf("attempt %d: ok=%v err=%v calls=%d", i, ok, err, calls)
		}
	}
}

func TestOnceOnCluster(t *testing.T) {
	ctx := t.Context()
	if _, err := OnceOnCluster(ctx, nil, "shop", "key", 42, nil); err != ErrInvalid {
		t.Fatal(err)
	}
	role := sqltest.Step{SQL: "pg_is_in_recovery", Row: []driver.Value{true}}
	failure := errors.New("connection lost")
	db := sqltest.Open(t, role, begin, role, sqltest.Step{SQL: "INSERT INTO shanraq.operation_keys"}, sqltest.Step{SQL: "COMMIT", Err: failure})
	replica := sqltest.Open(t, sqltest.Step{SQL: role.SQL, Row: []driver.Value{false}})
	cluster, err := postgres.NewCluster(postgres.ClusterConfig{ProbeTimeout: time.Second, RefreshInterval: time.Minute}, db, replica)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	applied, err := OnceOnCluster(ctx, cluster, "shop", "key", 42, func(*sql.Tx) error { calls++; return nil })
	if applied || calls != 1 || !errors.Is(err, postgres.ErrCommitUnconfirmed) || !errors.Is(err, failure) {
		t.Fatal(applied, calls, err)
	}
}

func TestOnceFingerprintAndRollback(t *testing.T) {
	ctx := t.Context()
	digest := sha256.Sum256([]byte(`{"a":1,"z":2}`))
	insert := sqltest.Step{SQL: "INSERT INTO shanraq.operation_keys", Args: []any{"shop", "key", digest[:]}}
	duplicate := insert
	duplicate.Result = driver.RowsAffected(0)
	stored := sqltest.Step{SQL: "SELECT fingerprint", Args: []any{"shop", "key"}, Row: []driver.Value{digest[:]}}
	db := sqltest.Open(t,
		begin, insert, rollback, begin, insert, commit,
		begin, duplicate, stored, commit,
		begin, duplicate, sqltest.Step{SQL: stored.SQL, Row: []driver.Value{[]byte("different")}}, rollback)
	failed := errors.New("work failed")
	calls := 0
	work := func(*sql.Tx) error {
		calls++
		if calls == 1 {
			return failed
		}
		return nil
	}
	for i, want := range []error{failed, nil, nil, ErrConflict} {
		ok, err := Once(ctx, db, "shop", "key", map[string]int{"z": 2, "a": 1}, work)
		if ok != (i == 1) || !errors.Is(err, want) || calls != min(i+1, 2) {
			t.Fatalf("attempt %d: %v, %v, calls=%d", i, ok, err, calls)
		}
	}
	if ok, err := Once(ctx, db, "shop", "key", make(chan int), work); ok || err == nil {
		t.Fatal(ok, err)
	}
}

func TestSubscribeAndPublish(t *testing.T) {
	ctx := t.Context()
	create := sqltest.Step{SQL: "INSERT INTO shanraq.event_streams", Args: []any{"orders"}}
	group := sqltest.Step{SQL: "INSERT INTO shanraq.event_consumers", Args: []any{"orders", "replica", true}}
	failed := errors.New("cannot register")
	db := sqltest.Open(t,
		begin, create, sqltest.Step{SQL: group.SQL, Err: failed}, rollback,
		begin, create, group, commit,
		begin, sqltest.Step{SQL: "pg_notify", Args: []any{"orders", "42", notificationChannel("orders")}, Row: []driver.Value{int64(6), nil}}, commit,
		sqltest.Step{SQL: "SELECT head-ack", Args: []any{"orders", "replica"}, Row: []driver.Value{int64(1)}})
	if s, err := Subscribe(ctx, db, "orders", "replica", Latest); s != nil || !errors.Is(err, failed) {
		t.Fatal(s, err)
	}
	s, err := Subscribe(ctx, db, "orders", "replica", Latest)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := Publish(ctx, tx, "orders", make(chan int)); err == nil {
		t.Fatal("accepted channel")
	}
	if n, err := Publish(ctx, tx, "orders", 42); err != nil || n != 6 {
		t.Fatal(n, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if lag, err := s.Lag(ctx); err != nil || lag != 1 {
		t.Fatal(lag, err)
	}
}

var (
	cursor  = sqltest.Step{SQL: "SELECT ack", Args: []any{"orders", "worker"}, Row: []driver.Value{int64(5)}}
	event   = sqltest.Step{SQL: "LEFT JOIN shanraq.outbox", Args: []any{"orders", int64(5)}, Row: []driver.Value{int64(6), []byte("42"), time.Unix(100, 0)}}
	advance = sqltest.Step{SQL: "UPDATE shanraq.event_consumers", Args: []any{"orders", "worker", int64(6)}}
)

func TestCursorAdvancesOnlyOnSuccess(t *testing.T) {
	ctx := t.Context()
	failed := errors.New("handler failed")
	db := sqltest.Open(t,
		begin, cursor, sqltest.Step{SQL: event.SQL}, commit,
		begin, cursor, sqltest.Step{SQL: event.SQL, Row: []driver.Value{int64(0), nil, nil}}, rollback,
		begin, cursor, event, rollback,
		begin, cursor, event, advance, commit)
	s := Subscription{db, "orders", "worker"}
	hub := realtime.New(ctx, realtime.Options{})
	defer hub.Close()
	forward := Forward(hub.Channel("orders", realtime.Public))
	calls := 0
	handle := func(ctx context.Context, tx *sql.Tx, e Event) error {
		calls++
		if tx == nil || e.Topic != "orders" || e.Sequence != 6 || string(e.Payload) != "42" || !e.CreatedAt.Equal(time.Unix(100, 0)) {
			t.Fatalf("wrong event: %+v", e)
		}
		if calls == 1 {
			return failed
		}
		return forward(ctx, tx, e)
	}
	for i, want := range []error{nil, ErrGap, failed, nil} {
		ok, err := s.Next(ctx, handle)
		if ok != (i == 3) || !errors.Is(err, want) {
			t.Fatalf("attempt %d: %v, %v", i, ok, err)
		}
	}
	if calls != 2 || hub.Stats().Published != 1 {
		t.Fatal(calls, hub.Stats())
	}
}

func TestRetentionBounds(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ack, keep int64
		limit     int
		want      int64
		gap       bool
	}{
		{"no consumers", 0, 0, 10, 0, false},
		{"retained", 10, 9, 10, 0, false},
		{"slowest group", 5, 0, 10, 3, false},
		{"keep recent", 10, 3, 10, 5, false},
		{"batch limit", 10, 0, 2, 2, false},
		{"missing row", 10, 0, 2, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []sqltest.Step{begin,
				{SQL: "SELECT head,floor_seq", Row: []driver.Value{int64(10), int64(2)}},
				{SQL: "min(ack)", Row: []driver.Value{tc.ack}}}
			if tc.gap {
				steps = append(steps, sqltest.Step{SQL: "DELETE FROM shanraq.outbox", Result: driver.RowsAffected(1)}, rollback)
			} else {
				if tc.want > 0 {
					args := []any{"orders", 2 + tc.want}
					steps = append(steps, sqltest.Step{SQL: "DELETE FROM shanraq.outbox", Args: args, Result: driver.RowsAffected(tc.want)}, sqltest.Step{SQL: "SET floor_seq", Args: args})
				}
				steps = append(steps, commit)
			}
			n, err := Prune(t.Context(), sqltest.Open(t, steps...), "orders", tc.keep, tc.limit)
			if n != tc.want || tc.gap && !errors.Is(err, ErrGap) || !tc.gap && err != nil {
				t.Fatal(n, err)
			}
		})
	}
}
