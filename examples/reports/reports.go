// Package reports shows how an application can share a PostgreSQL pool between
// permission checks, HTTP producers, a recurring schedule and a worker.
package reports

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"shanraq.com"
	"shanraq.com/auth"
	"shanraq.com/queue"
	"shanraq.com/scheduler"
)

// Routes exposes a protected endpoint for requesting a report.
func Routes(db *sql.DB) http.Handler {
	tokens := auth.Tokens{DB: db}
	mux := http.NewServeMux()
	type response struct {
		Queued bool `json:"queued"`
	}
	create := shanraq.JSON(http.StatusAccepted, func(r *http.Request) (response, error) {
		id, _ := auth.Subject(r.Context())
		ok, err := queue.Enqueue(r.Context(), db, queue.Job{Kind: "report", Payload: map[string]string{"subject": id}})
		return response{ok}, err
	})
	mux.Handle("POST /reports", auth.Require(tokens.Lookup, "reports:create")(create))
	return mux
}

// Run starts an hourly schedule and a worker. The application supplies the
// report implementation and owns cancellation and database shutdown.
func Run(ctx context.Context, db *sql.DB, report queue.Handler) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	worker := queue.Worker{DB: db, Handlers: map[string]queue.Handler{"report": report}}
	task := scheduler.Task{Name: "hourly-report", Every: time.Hour, Job: queue.Job{Kind: "report", Payload: map[string]string{"subject": "system"}}}
	done := make(chan error, 2)
	go func() { done <- worker.Run(ctx, time.Second) }()
	go func() { done <- scheduler.Run(ctx, db, time.Minute, task) }()
	err := <-done
	stop()
	<-done
	return err
}
