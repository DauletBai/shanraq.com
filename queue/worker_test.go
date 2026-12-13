package queue

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"shanraq.com/internal/sqltest"
)

func TestEnqueueFailuresAndDeduplication(t *testing.T) {
	unavailable := errors.New("unavailable")
	job := Job{Kind: "report", Key: "daily", Payload: 42, At: time.Unix(100, 0), MaxAttempts: 2}
	args := []any{"report", "42", "daily", job.At, int64(2)}
	db := sqltest.Open(t,
		sqltest.Step{SQL: enqueue, Args: args, Err: unavailable},
		sqltest.Step{SQL: enqueue, Args: args, Result: driver.RowsAffected(0)},
	)
	for _, want := range []error{unavailable, nil} {
		if ok, err := Enqueue(t.Context(), db, job); ok || !errors.Is(err, want) {
			t.Fatalf("enqueue = %v, %v, want false, %v", ok, err, want)
		}
	}
	job.Payload = make(chan int)
	if ok, err := Enqueue(t.Context(), db, job); ok || err == nil {
		t.Fatal(ok, err)
	}
}

func claimStep(attempt int64) sqltest.Step {
	return sqltest.Step{SQL: claim, Args: []any{int64(60000), `["report"]`}, Row: []driver.Value{int64(7), "report", []byte("42"), attempt}}
}

func TestWorkerFinish(t *testing.T) {
	failed := errors.New("delivery failed")
	offline := errors.New("offline")
	for _, tc := range []struct {
		name                     string
		handlerErr, errorOnWrite error
		result                   driver.Result
		want                     error
	}{
		{"accepted", nil, nil, driver.RowsAffected(1), nil},
		{"retry", failed, nil, driver.RowsAffected(1), failed},
		{"reclaimed", failed, nil, driver.RowsAffected(0), ErrLeaseLost},
		{"finish failed", failed, offline, nil, offline},
		{"missing count", failed, nil, driver.ResultNoRows, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := sqltest.Open(t, claimStep(12), sqltest.Step{SQL: finish, Args: []any{int64(7), int64(12), tc.handlerErr == nil, int64(1024)}, Err: tc.errorOnWrite, Result: tc.result})
			calls := 0
			w := Worker{DB: db, Handlers: map[string]Handler{"report": func(ctx context.Context, d Delivery) error {
				calls++
				if d.ID != 7 || d.Kind != "report" || d.Attempt != 12 || string(d.Payload) != "42" {
					t.Fatal(d)
				}
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("missing lease deadline")
				}
				return tc.handlerErr
			}}}
			ran, err := w.Once(t.Context())
			if !ran || calls != 1 || tc.handlerErr != nil && !errors.Is(err, tc.handlerErr) {
				t.Fatal(ran, err, calls)
			}
			if tc.result == driver.ResultNoRows {
				if err == nil || err.Error() == failed.Error() {
					t.Fatalf("lost count error: %v", err)
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestLateSuccessIsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		step := claimStep(1)
		step.Args[0] = int64(1000)
		db := sqltest.Open(t, step, sqltest.Step{SQL: finish, Args: []any{int64(7), int64(1), false, int64(1)}})
		w := Worker{DB: db, Lease: time.Second, Handlers: map[string]Handler{"report": func(ctx context.Context, _ Delivery) error {
			start := time.Now()
			<-ctx.Done()
			if time.Since(start) != 900*time.Millisecond {
				t.Fatal("unexpected lease budget")
			}
			return nil
		}}}
		if ran, err := w.Once(t.Context()); !ran || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(ran, err)
		}
	})
}

func TestRunPollAndDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := sqltest.Open(t, sqltest.Step{SQL: claim, Err: errors.New("unavailable")}, sqltest.Step{SQL: claim},
			claimStep(1), sqltest.Step{SQL: finish}, sqltest.Step{SQL: claim})
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 2500*time.Millisecond)
		defer cancel()
		w := Worker{DB: db, Handlers: map[string]Handler{"report": func(context.Context, Delivery) error {
			if time.Since(start) != 2*time.Second {
				t.Fatal("incorrect poll interval")
			}
			return nil
		}}}
		if err := w.Run(ctx, 0); err == nil {
			t.Fatal("accepted zero interval")
		}
		if err := w.Run(ctx, time.Second); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 2500*time.Millisecond {
			t.Fatal(err)
		}
	})
}

func TestWorkerRejectsInvalidLeaseAndMissingDB(t *testing.T) {
	for _, w := range []Worker{{}, {DB: sqltest.Open(t), Lease: time.Millisecond}} {
		w.Handlers = map[string]Handler{"report": func(context.Context, Delivery) error { return nil }}
		if ran, err := w.Once(t.Context()); ran || err == nil {
			t.Fatal(ran, err)
		}
	}
}
