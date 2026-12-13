package postgres

import (
	"database/sql"
	"errors"
	"time"
)

// PoolConfig sets an explicit connection budget on an application-owned pool.
// MaxOpen must be positive. Zero MaxIdle disables idle connections. Zero
// durations disable the corresponding expiry policy.
type PoolConfig struct {
	MaxOpen     int
	MaxIdle     int
	MaxIdleTime time.Duration
	MaxLifetime time.Duration
}

// Apply validates all settings before changing the pool. Call it at startup,
// before sharing db with handlers and workers. It does not open connections.
func (c PoolConfig) Apply(db *sql.DB) error {
	switch {
	case db == nil:
		return errors.New("postgres: nil pool")
	case c.MaxOpen <= 0:
		return errors.New("postgres: MaxOpen must be positive")
	case c.MaxIdle < 0 || c.MaxIdle > c.MaxOpen:
		return errors.New("postgres: MaxIdle must be between zero and MaxOpen")
	case c.MaxIdleTime < 0 || c.MaxLifetime < 0:
		return errors.New("postgres: negative connection duration")
	}
	db.SetMaxOpenConns(c.MaxOpen)
	db.SetMaxIdleConns(c.MaxIdle)
	db.SetConnMaxIdleTime(c.MaxIdleTime)
	db.SetConnMaxLifetime(c.MaxLifetime)
	return nil
}
