package distributed

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"time"
)

// WaitFunc waits for one PostgreSQL notification using the underlying
// driver connection. Respect ctx and never retain raw after returning.
type WaitFunc func(ctx context.Context, raw any) error

// Options configures one subscriber loop. Set ListenDB and Wait together
// to add low-latency wakeups. Polling remains active during listener outages.
type Options struct {
	Poll     time.Duration // default 5 seconds
	Timeout  time.Duration // default 30 seconds per transaction
	ListenDB *sql.DB       // separate pool with one dedicated session per loop
	Wait     WaitFunc
}

func (o Options) validate(work *sql.DB) error {
	if o.Poll < 0 || o.Timeout < 0 || (o.Wait == nil) != (o.ListenDB == nil) || o.ListenDB != nil && o.ListenDB == work {
		return ErrInvalid
	}
	return nil
}

// Run consumes available events immediately and retries failed deliveries
// with bounded backoff. Stop by cancelling ctx. A failed event holds up
// subsequent events in this group until the handler succeeds.
func (s *Subscription) Run(ctx context.Context, o Options, handle Handler) error {
	if s == nil || s.db == nil || handle == nil {
		return ErrInvalid
	}
	if err := o.validate(s.db); err != nil {
		return err
	}
	if o.Poll == 0 {
		o.Poll = 5 * time.Second
	}
	if o.Timeout == 0 {
		o.Timeout = 30 * time.Second
	}
	wake := make(chan struct{}, 1)
	if o.Wait != nil {
		listenCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.watch(listenCtx, o, wake)
		}()
		defer func() { cancel(); <-done }()
	}
	retry := time.Duration(0)
	for ctx.Err() == nil {
		attempt, cancel := context.WithTimeout(ctx, o.Timeout)
		ok, err := s.nextAttempt(attempt, handle)
		cancel()
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			slog.ErrorContext(ctx, "event delivery failed", "topic", s.topic, "group", s.group, "error", err)
			retry = nextDelay(retry)
			pause(ctx, retry, nil)
			continue
		}
		retry = 0
		if !ok {
			pause(ctx, o.Poll, wake)
		}
	}
	return ctx.Err()
}

func (s *Subscription) nextAttempt(ctx context.Context, handle Handler) (ok bool, err error) {
	defer func() {
		if recover() != nil {
			ok = false
			err = errors.New("distributed: handler panicked")
		}
	}()
	return s.Next(ctx, handle)
}

func nextDelay(d time.Duration) time.Duration {
	if d == 0 {
		return 250 * time.Millisecond
	}
	return min(2*d, 30*time.Second)
}

func pause(ctx context.Context, d time.Duration, wake <-chan struct{}) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	case <-wake:
	}
}

func (s *Subscription) watch(ctx context.Context, o Options, wake chan<- struct{}) {
	var retry time.Duration
	signal := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	for ctx.Err() == nil {
		started := time.Now()
		err := s.listen(ctx, o, signal)
		if time.Since(started) >= time.Minute {
			retry = 0
		}
		if ctx.Err() != nil {
			return
		}
		slog.WarnContext(ctx, "event listener unavailable, polling continues", "topic", s.topic, "error", err)
		retry = nextDelay(retry)
		pause(ctx, retry, nil)
	}
}

func (s *Subscription) listen(ctx context.Context, o Options, signal func()) error {
	conn, err := o.ListenDB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// Discard the session on exit. No LISTEN registration or queued
	// notifications should leak to the next user of the connection pool.
	defer conn.Raw(func(any) error { return driver.ErrBadConn })
	if _, err = conn.ExecContext(ctx, "LISTEN "+notificationChannel(s.topic)); err != nil {
		return err
	}
	// Reconcile after LISTEN commits, including on every reconnect.
	signal()
	for ctx.Err() == nil {
		err = conn.Raw(func(raw any) error { return o.Wait(ctx, raw) })
		if err != nil {
			return err
		}
		signal()
	}
	return ctx.Err()
}
