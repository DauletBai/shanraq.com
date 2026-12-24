package postgres

import (
	"context"
	"database/sql"
)

// DBTX lets generated repositories participate in an application transaction.
type DBTX interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Transaction commits only when fn succeeds. A returned error or panic rolls back.
func Transaction(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Transaction obtains a gate slot before asking db for a connection and holds
// it through commit or rollback. A refusal never starts a transaction. Use
// the supplied tx for all work and do not re-enter the same gate.
func (g *Gate) Transaction(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	return g.Do(ctx, func() error {
		return Transaction(ctx, db, fn)
	})
}
