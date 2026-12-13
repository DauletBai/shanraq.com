package ratelimit

import (
	"context"
	"database/sql"
	_ "embed"
	"time"
)

// NewPostgres shares quotas across processes using the application's pool.
// Apply the rate limit migration first and schedule periodic Prune calls.
func NewPostgres(db *sql.DB) *Limiter {
	if db == nil {
		panic("ratelimit: database required")
	}
	return &Limiter{postgres{db}}
}

type postgres struct{ db *sql.DB }

//go:embed sql/take.sql
var takeSQL string

//go:embed sql/prune.sql
var pruneSQL string

func (s postgres) take(ctx context.Context, key [32]byte, p Policy) (bool, time.Duration, error) {
	var allowed bool
	var debt int64
	step := p.Every.Microseconds()
	err := s.db.QueryRowContext(ctx, takeSQL, key[:], step, step*int64(p.Burst)).Scan(&allowed, &debt)
	return allowed, time.Duration(debt) * time.Microsecond, err
}

func (s postgres) prune(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx, pruneSQL)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
