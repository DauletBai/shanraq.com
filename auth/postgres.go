package auth

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"time"

	"shanraq.com/postgres"
)

//go:embed sql/create.sql
var createSQL string

//go:embed sql/start.sql
var startSQL string

//go:embed sql/resume.sql
var resumeSQL string

//go:embed sql/replace.sql
var replaceSQL string

type postgresStore struct{ db postgres.DBTX }

// NewPostgresStore uses an application-owned pool and the sessions migration.
func NewPostgresStore(db *sql.DB) SessionStore {
	if db == nil {
		return nil
	}
	return postgresStore{db}
}

// NewSessionStore binds account work to an application-owned pool or transaction.
// The caller must keep it alive for the lifetime of the returned store.
func NewSessionStore(db postgres.DBTX) SessionStore {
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
		dest = append(dest, &a.Hash, &a.Disabled, &a.Email, &a.Factor, &a.RescueHash, &a.Step)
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
	return readAccount(p.db.QueryRowContext(ctx, `SELECT username,roles,permissions,revision,password_hash,disabled,email,totp_key,rescue_hash,totp_step FROM shanraq.accounts WHERE username=$1`, name), true)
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
	err = p.db.QueryRowContext(ctx, replaceSQL, a.Username, a.Revision, a.Hash, string(roles), string(grants), a.Disabled, a.Email, a.Factor, a.RescueHash, a.Step).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	return err
}

func (p postgresStore) start(ctx context.Context, key, previous [32]byte, v session) error {
	var name string
	err := p.db.QueryRowContext(ctx, startSQL, key[:], v.Username, v.Revision, v.Expires, v.IdleUntil, previous[:], v.Label, v.Started).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalid
	}
	return err
}

func (p postgresStore) resume(ctx context.Context, key [32]byte, now, until time.Time) (account, error) {
	return readAccount(p.db.QueryRowContext(ctx, resumeSQL, key[:], now, until), false)
}

func (p postgresStore) revoke(ctx context.Context, key [32]byte) (string, error) {
	var name string
	err := p.db.QueryRowContext(ctx, `DELETE FROM shanraq.sessions WHERE digest=$1 RETURNING username`, key[:]).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

func (p postgresStore) prune(ctx context.Context, now time.Time) (int64, error) {
	result, err := p.db.ExecContext(ctx, `DELETE FROM shanraq.sessions WHERE idle_until<=$1`, now)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

//go:embed sql/consume.sql
var consumeSQL string

//go:embed sql/devices.sql
var devicesSQL string

//go:embed sql/disconnect.sql
var disconnectSQL string

func (p postgresStore) consume(ctx context.Context, a account, step int64) error {
	var name string
	err := p.db.QueryRowContext(ctx, consumeSQL, a.Username, a.Revision, step).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalid
	}
	return err
}

func (p postgresStore) devices(ctx context.Context, name string, current [32]byte, now time.Time) ([]Device, error) {
	rows, err := p.db.QueryContext(ctx, devicesSQL, name, current[:], now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var devices []Device
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.Label, &d.Started, &d.LastSeen, &d.Current); err != nil {
			return nil, err
		}
		devices = append(devices, d)
	}
	return devices, rows.Err()
}

func (p postgresStore) disconnect(ctx context.Context, name, id string, current [32]byte) error {
	var owner string
	err := p.db.QueryRowContext(ctx, disconnectSQL, name, id, current[:]).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalid
	}
	return err
}

func (p postgresStore) appendEvent(ctx context.Context, name string, e Event) error {
	_, err := p.db.ExecContext(ctx, `INSERT INTO shanraq.account_events(username,action,occurred_at) VALUES($1,$2,$3)`, name, e.Action, e.At)
	return err
}

func (p postgresStore) events(ctx context.Context, name string) ([]Event, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT action,occurred_at FROM shanraq.account_events WHERE username=$1 ORDER BY id DESC LIMIT 50`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Action, &e.At); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (p postgresStore) purgeEvents(ctx context.Context, before time.Time) (int64, error) {
	result, err := p.db.ExecContext(ctx, `DELETE FROM shanraq.account_events WHERE occurred_at<$1`, before)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

//go:embed sql/inspect.sql
var inspectSQL string

func (p postgresStore) inspect(ctx context.Context, key [32]byte, now time.Time) (account, error) {
	return readAccount(p.db.QueryRowContext(ctx, inspectSQL, key[:], now), false)
}
