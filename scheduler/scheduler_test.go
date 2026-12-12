package scheduler

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"shanraq.com/queue"
	"testing"
	"time"
)

type sink map[string]int

func (s sink) ExecContext(_ context.Context, _ string, args ...any) (sql.Result, error) {
	key := args[2].(string)
	s[key]++
	return driver.RowsAffected(1), nil
}

func TestSlots(t *testing.T) {
	db := make(sink)
	task := Task{Name: "digest", Every: time.Hour, Job: queue.Job{Kind: "send"}}
	start := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	for _, delta := range []time.Duration{0, time.Minute, time.Hour} {
		if err := Tick(t.Context(), db, start.Add(delta), task); err != nil {
			t.Fatal(err)
		}
	}
	if len(db) != 2 || db["schedule:digest:2026-12-12T10:00:00Z"] != 2 {
		t.Error(db)
	}
	if err := Tick(t.Context(), db, start, task, task); err == nil {
		t.Error("accepted duplicate task")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Run(ctx, db, time.Second, task); err != context.Canceled {
		t.Error(err)
	}
}
