// Package scheduler publishes recurring jobs with a unique key per time slot.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"shanraq.com/queue"
)

// Task schedules a job once per UTC-aligned interval. Name must be unique.
type Task struct {
	Name  string
	Every time.Duration
	Job   queue.Job
}

// Tick enqueues the current slot only. Multiple processes may tick concurrently.
func Tick(ctx context.Context, db queue.Executor, now time.Time, tasks ...Task) error {
	names := map[string]bool{}
	for _, task := range tasks {
		if task.Name == "" || names[task.Name] || task.Every < time.Second || task.Job.Kind == "" || task.Job.Key != "" || !task.Job.At.IsZero() {
			return fmt.Errorf("scheduler: invalid or duplicate task %q", task.Name)
		}
		names[task.Name] = true
	}
	for _, task := range tasks {
		job := task.Job
		job.At = now.UTC().Truncate(task.Every)
		job.Key = "schedule:" + task.Name + ":" + job.At.Format(time.RFC3339Nano)
		if _, err := queue.Enqueue(ctx, db, job); err != nil {
			return fmt.Errorf("%s: %w", task.Name, err)
		}
	}
	return nil
}

// Run ticks immediately and then at the requested resolution. Offline slots are skipped.
func Run(ctx context.Context, db queue.Executor, resolution time.Duration, tasks ...Task) error {
	if resolution <= 0 || len(tasks) == 0 {
		return errors.New("scheduler: tasks and a positive resolution required")
	}
	for _, task := range tasks {
		if resolution > task.Every {
			return errors.New("scheduler: resolution exceeds task interval")
		}
	}
	ticker := time.NewTicker(resolution)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := Tick(ctx, db, time.Now(), tasks...); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return ctx.Err()
}
