// Package distributed coordinates application replicas through PostgreSQL.
// All writes in a callback must use its transaction.
package distributed

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"shanraq.com/postgres"
)

var (
	ErrConflict = errors.New("distributed: idempotency key reused with different input")
	ErrInvalid  = errors.New("distributed: invalid configuration or arguments")
	name        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)
)

type Work func(*sql.Tx) error

// TryRun immediately skips work when another transaction owns key.
// A commit, rollback or lost database session releases the lock.
func TryRun(ctx context.Context, db *sql.DB, key string, work Work) (bool, error) {
	if db == nil || !name.MatchString(key) || work == nil {
		return false, ErrInvalid
	}
	digest := sha256.Sum256([]byte("shanraq.lock:" + key))
	id := int64(binary.BigEndian.Uint64(digest[:8]))
	var held bool
	err := postgres.Transaction(ctx, db, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock($1::bigint)", id).Scan(&held); err != nil || !held {
			return err
		}
		return work(tx)
	})
	return held && err == nil, err
}

// Once commits work and the operation key in the same transaction. Scope
// should include the tenant, operation and version. Include all inputs
// that affect the operation in input. A matching retry returns false, nil.
func Once(ctx context.Context, db *sql.DB, scope, key string, input any, work Work) (bool, error) {
	if db == nil {
		return false, ErrInvalid
	}
	return once(ctx, func(ctx context.Context, fn func(*sql.Tx) error) error {
		return postgres.Transaction(ctx, db, fn)
	}, scope, key, input, work)
}

// OnceOnCluster uses the same durable operation keys as Once on the selected
// primary. Only a caller can initiate a retry after an unconfirmed commit.
func OnceOnCluster(ctx context.Context, cluster *postgres.Cluster, scope, key string, input any, work Work) (bool, error) {
	if cluster == nil {
		return false, ErrInvalid
	}
	return once(ctx, cluster.Transaction, scope, key, input, work)
}

func once(ctx context.Context, transaction func(context.Context, func(*sql.Tx) error) error, scope, key string, input any, work Work) (bool, error) {
	if !name.MatchString(scope) || key == "" || len(key) > 256 || !utf8.ValidString(key) || strings.ContainsRune(key, 0) || work == nil {
		return false, ErrInvalid
	}
	b, err := json.Marshal(input, json.Deterministic(true))
	if err != nil {
		return false, err
	}
	digest := sha256.Sum256(b)
	var applied bool
	err = transaction(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `INSERT INTO shanraq.operation_keys(scope,key,fingerprint)
 VALUES ($1,$2,$3) ON CONFLICT (scope,key) DO NOTHING`, scope, key, digest[:])
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows == 1 {
			applied = true
			return work(tx)
		}
		var stored []byte
		if err := tx.QueryRowContext(ctx, `SELECT fingerprint FROM shanraq.operation_keys
 WHERE scope=$1 AND key=$2`, scope, key).Scan(&stored); err != nil {
			return err
		}
		if !bytes.Equal(stored, digest[:]) {
			return ErrConflict
		}
		return nil
	})
	return applied && err == nil, err
}
