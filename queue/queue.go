// Package queue provides at-least-once delivery backed by PostgreSQL.
package queue

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

//go:embed sql/enqueue.sql
var enqueue string

//go:embed sql/claim.sql
var claim string

//go:embed sql/finish.sql
var finish string

// Executor accepts both *sql.DB and *sql.Tx for transactional enqueue.
type Executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

type Job struct {
	Kind        string
	Payload     any
	Key         string
	At          time.Time
	MaxAttempts int
}

// Enqueue returns false without an error if the nonempty key already exists.
func Enqueue(ctx context.Context, db Executor, j Job) (bool, error) {
	if j.MaxAttempts == 0 {
		j.MaxAttempts = 5
	}
	if j.Kind == "" || j.MaxAttempts < 1 || j.MaxAttempts > 100 {
		return false, errors.New("queue: invalid job")
	}
	if j.At.IsZero() {
		j.At = time.Now()
	}
	payload, err := json.Marshal(j.Payload)
	if err != nil {
		return false, err
	}
	result, err := db.ExecContext(ctx, enqueue, j.Kind, string(payload), j.Key, j.At, j.MaxAttempts)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

type Delivery struct {
	ID      int64
	Kind    string
	Payload []byte
	Attempt int
}
type Handler func(context.Context, Delivery) error

type Worker struct {
	DB       *sql.DB
	Handlers map[string]Handler
	Lease    time.Duration
}

var ErrLeaseLost = errors.New("queue: lease lost")

func dispatch(ctx context.Context, h Handler, d Delivery) (err error) {
	if h == nil {
		return fmt.Errorf("queue: missing handler for %q", d.Kind)
	}
	defer func() {
		if recover() != nil {
			err = errors.New("queue: handler panicked")
		}
	}()
	return h(ctx, d)
}

// Once claims at most one job. Handlers must respect cancellation and be
// idempotent. A crashed worker's lease expires without a separate reaper.
func (w Worker) Once(ctx context.Context) (bool, error) {
	if w.Lease == 0 {
		w.Lease = time.Minute
	}
	if w.Lease < time.Second || w.DB == nil {
		return false, errors.New("queue: database and lease of at least one second required")
	}
	var d Delivery
	err := w.DB.QueryRowContext(ctx, claim, w.Lease.Milliseconds()).Scan(&d.ID, &d.Kind, &d.Payload, &d.Attempt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	work, cancel := context.WithTimeout(ctx, w.Lease*9/10)
	defer cancel()
	runErr := dispatch(work, w.Handlers[d.Kind], d)
	if runErr == nil {
		runErr = work.Err()
	}
	result, err := w.DB.ExecContext(ctx, finish, d.ID, d.Attempt, runErr == nil, 1<<min(d.Attempt-1, 10))
	if err != nil {
		return true, errors.Join(runErr, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return true, errors.Join(runErr, err)
	}
	if n == 0 {
		return true, errors.Join(runErr, ErrLeaseLost)
	}
	return true, runErr
}

// Run polls until cancellation. Each invocation handles one job at a time.
func (w Worker) Run(ctx context.Context, poll time.Duration) error {
	if poll <= 0 || w.DB == nil || w.Lease != 0 && w.Lease < time.Second {
		return errors.New("queue: invalid worker configuration")
	}
	for ctx.Err() == nil {
		ran, err := w.Once(ctx)
		if err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "queue worker", "error", err)
		}
		if ran && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(poll):
		}
	}
	return ctx.Err()
}
