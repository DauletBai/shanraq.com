package auth

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"time"
)

//go:embed sql/create.sql
var createSQL string

//go:embed sql/start.sql
var startSQL string

//go:embed sql/resume.sql
var resumeSQL string

//go:embed sql/replace.sql
var replaceSQL string

type postgresStore struct{ db *sql.DB }

// NewPostgresStore uses an application-owned pool and the sessions migration.
func NewPostgresStore(db *sql.DB) SessionStore {
	if db == nil {
		return nil
	}
	return postgresStore{db}
}

func (p postgresStore) create(ctx context.Context, a account) error {
	roles, err := json.Marshal(a.Roles)
	if err != nil {
		return err
	}
	result, err := p.db.ExecContext(ctx, createSQL, a.Username, a.Hash, string(roles))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrUserExists
	}
	return err
}

func readAccount(row *sql.Row, withPassword bool) (account, error) {
	var a account
	var roles, grants []byte
	dest := []any{&a.Username, &roles, &grants, &a.Revision}
	if withPassword {
		dest = append(dest, &a.Hash, &a.Disabled)
	}
	err := row.Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return account{}, ErrInvalid
	}
	if err != nil {
		return account{}, err
	}
	if err = json.Unmarshal(roles, &a.Roles); err != nil {
		return account{}, err
	}
	if err = json.Unmarshal(grants, &a.Permissions); err != nil {
		return account{}, err
	}
	return a, nil
}

func (p postgresStore) load(ctx context.Context, name string) (account, error) {
	return readAccount(p.db.QueryRowContext(ctx, `SELECT username,roles,permissions,revision,password_hash,disabled FROM shanraq.accounts WHERE username=$1`, name), true)
}

func (p postgresStore) replace(ctx context.Context, a account) error {
	roles, err := json.Marshal(a.Roles)
	if err != nil {
		return err
	}
	grants, err := json.Marshal(a.Permissions)
	if err != nil {
		return err
	}
	var name string
	err = p.db.QueryRowContext(ctx, replaceSQL, a.Username, a.Revision, a.Hash, string(roles), string(grants), a.Disabled).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	return err
}

func (p postgresStore) start(ctx context.Context, key, previous [32]byte, v session) error {
	var name string
	err := p.db.QueryRowContext(ctx, startSQL, key[:], v.Username, v.Revision, v.Expires, v.IdleUntil, previous[:]).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalid
	}
	return err
}

func (p postgresStore) resume(ctx context.Context, key [32]byte, now, until time.Time) (account, error) {
	return readAccount(p.db.QueryRowContext(ctx, resumeSQL, key[:], now, until), false)
}

func (p postgresStore) revoke(ctx context.Context, key [32]byte) error {
	_, err := p.db.ExecContext(ctx, `DELETE FROM shanraq.sessions WHERE digest=$1`, key[:])
	return err
}

func (p postgresStore) prune(ctx context.Context, now time.Time) (int64, error) {
	result, err := p.db.ExecContext(ctx, `DELETE FROM shanraq.sessions WHERE idle_until<=$1`, now)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
