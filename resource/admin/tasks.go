package admin

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"regexp"
	"slices"
	"time"

	"shanraq.com/auth"
	"shanraq.com/jethttp/web"
	"shanraq.com/postgres"
	"shanraq.com/queue"
	"shanraq.com/scheduler"
)

// Task registers a trusted workspace operation. Handle must tolerate repeated
// delivery and respect cancellation. Every zero means manual dispatch only.
type Task struct {
	Name        string
	Every       time.Duration
	MaxAttempts int
	Handle      func(context.Context, *sql.DB, queue.Delivery) error
}

// Tasks configures the complete allowlist before serving or running a worker.
// Periods are whole minutes. The default retry budget is five total attempts.
func (p *Panel) Tasks(tasks ...Task) error {
	registered := slices.Clone(tasks)
	seen := make(map[string]bool)
	for i, task := range registered {
		if !identifier.MatchString(task.Name) || seen[task.Name] || task.Handle == nil ||
			task.Every < 0 || task.Every%time.Minute != 0 || task.MaxAttempts < 0 || task.MaxAttempts > 100 {
			return errors.New("admin: invalid or duplicate task")
		}
		seen[task.Name] = true
		if task.MaxAttempts == 0 {
			registered[i].MaxAttempts = 5
		}
	}
	if p.flow != nil && p.flow.OnApplied != "" && !slices.ContainsFunc(registered, func(t Task) bool { return t.Name == p.flow.OnApplied && t.Every == 0 }) {
		return errors.New("admin: cannot remove the workflow task")
	}
	p.tasks = registered
	return nil
}

func (p Panel) jobKind(name string) string { return "admin:" + p.name + ":" + name }

// RunTasks runs a dedicated worker for the selected workspace. Periodic jobs
// share a slot key across replicas. No missed slots are replayed on restart.
func (p Panel) RunTasks(ctx context.Context) error {
	if len(p.tasks) == 0 {
		return errors.New("admin: register tasks before starting a worker")
	}
	if err := p.verify(ctx, p.db); err != nil {
		return err
	}
	worker := queue.Worker{DB: p.db, Handlers: map[string]queue.Handler{}}
	var periodic []scheduler.Task
	for _, task := range p.tasks {
		kind := p.jobKind(task.Name)
		worker.Handlers[kind] = func(ctx context.Context, d queue.Delivery) error {
			return task.Handle(ctx, p.db, d)
		}
		if task.Every > 0 {
			periodic = append(periodic, scheduler.Task{Name: kind, Every: task.Every, Job: queue.Job{
				Kind: kind, Payload: struct{}{}, MaxAttempts: task.MaxAttempts,
			}})
		}
	}
	if len(periodic) == 0 {
		return worker.Run(ctx, time.Second)
	}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	scheduled := make(chan error, 1)
	go func() {
		scheduled <- scheduler.Run(run, p.db, 30*time.Second, periodic...)
		cancel()
	}()
	err := worker.Run(run, time.Second)
	cancel()
	if e := <-scheduled; e != nil && !errors.Is(e, context.Canceled) {
		return e
	}
	return err
}

type taskInfo struct {
	Name        string `json:"name"`
	Minutes     int    `json:"minutes"`
	MaxAttempts int    `json:"maxAttempts"`
}

type jobInfo struct {
	ID          string     `json:"id"`
	Task        string     `json:"task"`
	State       string     `json:"state"`
	Attempts    int        `json:"attempts"`
	MaxAttempts int        `json:"maxAttempts"`
	Available   time.Time  `json:"available"`
	Finished    *time.Time `json:"finished"`
}

func (p *Panel) jobs(w *web.Response, r *web.Request) {
	state := r.URL.Query().Get("state")
	switch state {
	case "", "ready", "running", "failed", "done":
	default:
		writeError(w, errRejected)
		return
	}
	tasks := []taskInfo{}
	var kinds []string
	names := make(map[string]string)
	for _, task := range p.tasks {
		kind := p.jobKind(task.Name)
		names[kind] = task.Name
		kinds = append(kinds, kind)
		if p.flow != nil && task.Name == p.flow.OnApplied {
			continue
		}
		tasks = append(tasks, taskInfo{task.Name, int(task.Every / time.Minute), task.MaxAttempts})
	}
	data, err := json.Marshal(kinds)
	if err != nil {
		failure(w)
		return
	}
	rows, err := p.db.QueryContext(r.Context(), `SELECT id::text,kind,state,attempts,max_attempts,available_at,finished_at
		FROM shanraq.jobs WHERE kind IN (SELECT jsonb_array_elements_text($1::jsonb))
		AND ($2='' OR state=$2) ORDER BY id DESC LIMIT 30`, string(data), state)
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	jobs := []jobInfo{}
	for rows.Next() {
		var job jobInfo
		var kind string
		if err := rows.Scan(&job.ID, &kind, &job.State, &job.Attempts, &job.MaxAttempts, &job.Available, &job.Finished); err != nil {
			failure(w)
			return
		}
		job.Task = names[kind]
		jobs = append(jobs, job)
	}
	if rows.Err() != nil {
		failure(w)
		return
	}
	web.JSON(w, 200, map[string]any{"tasks": tasks, "jobs": jobs})
}

type jobCommand struct {
	Action  string `json:"action"`
	Task    string `json:"task"`
	Key     string `json:"key"`
	Minutes int    `json:"minutes"`
	ID      string `json:"id"`
	Attempt int    `json:"attempt"`
}

var jobKey = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")
var errJobConflict = errors.New("job already submitted or state changed")

func (p *Panel) manageJob(w *web.Response, r *web.Request) {
	var cmd jobCommand
	if len(r.Body) > 1024 || json.Unmarshal(r.Body, &cmd, json.RejectUnknownMembers(true)) != nil {
		writeError(w, errRejected)
		return
	}
	idx := slices.IndexFunc(p.tasks, func(t Task) bool { return t.Name == cmd.Task })
	if idx < 0 {
		writeError(w, errRejected)
		return
	}
	ctx := r.Context()
	user, _ := auth.Current(ctx)
	kind := p.jobKind(cmd.Task)
	err := postgres.Transaction(ctx, p.db, func(tx *sql.Tx) error {
		switch cmd.Action {
		case "enqueue":
			if (p.flow != nil && cmd.Task == p.flow.OnApplied) || !jobKey.MatchString(cmd.Key) || cmd.Minutes < 0 || cmd.Minutes > 43200 || cmd.ID != "" || cmd.Attempt != 0 {
				return errRejected
			}
			added, err := queue.Enqueue(ctx, tx, queue.Job{Kind: kind, Key: kind + ":" + user.Username + ":" + cmd.Key,
				At: time.Now().Add(time.Duration(cmd.Minutes) * time.Minute), Payload: struct{}{}, MaxAttempts: p.tasks[idx].MaxAttempts})
			if err != nil {
				return err
			}
			if !added {
				return errJobConflict
			}
		case "retry":
			id, ok := positiveID(cmd.ID)
			if !ok || cmd.Attempt < 1 || cmd.Attempt >= 100 || cmd.Key != "" || cmd.Minutes != 0 {
				return errRejected
			}
			// Keep the delivery ID and monotonically increasing attempt number.
			result, err := tx.ExecContext(ctx, `UPDATE shanraq.jobs SET state='ready',max_attempts=attempts+1,
				finished_at=NULL,available_at=now() WHERE id=$1 AND kind=$2 AND state='failed' AND attempts=$3`, id, kind, cmd.Attempt)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return errJobConflict
			}
		default:
			return errRejected
		}
		target := cmd.Task
		if cmd.ID != "" {
			target += "#" + cmd.ID
		}
		return p.log(ctx, tx, user.Username, "job_"+cmd.Action, target)
	})
	if errors.Is(err, errJobConflict) {
		web.JSON(w, 409, map[string]string{"error": "job_conflict"})
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(204)
}
