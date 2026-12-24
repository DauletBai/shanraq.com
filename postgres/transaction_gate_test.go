package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"shanraq.com/internal/sqltest"
	"shanraq.com/postgres"
)

func TestScheduledTransaction(t *testing.T) {
	failure := errors.New("failed")
	for _, tc := range []struct {
		name                         string
		end                          string
		beginErr, workErr, commitErr error
	}{
		{"commit", "COMMIT", nil, nil, nil},
		{"rollback", "ROLLBACK", nil, failure, nil},
		{"panic", "ROLLBACK", nil, nil, nil},
		{"begin failure", "", failure, nil, nil},
		{"commit failure", "COMMIT", nil, nil, failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []sqltest.Step{{SQL: "BEGIN", Err: tc.beginErr}}
			if tc.end != "" {
				steps = append(steps, sqltest.Step{SQL: "insert"}, sqltest.Step{SQL: tc.end, Err: tc.commitErr})
			}
			db := sqltest.Open(t, steps...)
			gate, err := postgres.NewGate(1, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			work := func(tx *sql.Tx) error {
				if gate.Stats().Active != 1 {
					t.Fatal("missing transaction permit")
				}
				if _, err := tx.ExecContext(ctx, "insert"); err != nil {
					t.Fatal(err)
				}
				if tc.name == "panic" {
					panic(failure)
				}
				return tc.workErr
			}
			if err := gate.Do(ctx, func() error { return gate.Transaction(ctx, db, work) }); err != postgres.ErrBusy || db.Stats().OpenConnections != 0 {
				t.Fatal("refusal acquired a connection", err)
			}
			func() {
				if tc.name == "panic" {
					defer func() {
						if recover() != failure {
							t.Fatal("panic not propagated")
						}
					}()
				}
				err := gate.Transaction(ctx, db, work)
				if tc.name == "commit" && err != nil || tc.name != "commit" && err != failure {
					t.Fatal("unexpected transaction result", err)
				}
			}()
			if s := gate.Stats(); s != (postgres.GateStats{Rejected: 1}) || db.Stats().InUse != 0 {
				t.Fatal("leaked transaction", s, db.Stats())
			}
		})
	}
}

func TestGateDeadlineOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, err := postgres.NewGate(1, 1, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		ctx := t.Context()
		err = g.Do(ctx, func() error {
			for _, tt := range []struct {
				timeout time.Duration
				want    error
			}{{time.Second, context.DeadlineExceeded}, {3 * time.Second, postgres.ErrBusy}} {
				short, cancel := context.WithTimeout(ctx, tt.timeout)
				start := time.Now()
				err := g.Do(short, func() error { t.Fatal("admitted while full"); return nil })
				cancel()
				if err != tt.want || time.Since(start) != min(tt.timeout, 2*time.Second) {
					t.Fatal(err, time.Since(start))
				}
			}
			return nil
		})
		if err != nil || g.Stats() != (postgres.GateStats{Expired: 1}) {
			t.Fatal(err, g.Stats())
		}
	})
}
