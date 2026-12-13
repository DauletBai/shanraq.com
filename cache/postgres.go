package cache

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"time"
)

var (
	//go:embed sql/get.sql
	getSQL string
	//go:embed sql/put.sql
	putSQL string
	//go:embed sql/remove.sql
	removeSQL string
	//go:embed sql/invalidate.sql
	invalidateSQL string
	//go:embed sql/prune.sql
	pruneSQL string
)

type postgres struct{ db *sql.DB }

// NewPostgres uses the caller's connection pool and the shanraq.cache_entries
// table. Entries are shared across processes. Load coordination is local.
func NewPostgres(db *sql.DB) *Cache {
	if db == nil {
		panic("cache: database required")
	}
	return newCache(postgres{db})
}

func (p postgres) get(ctx context.Context, key string) ([]byte, error) {
	var data []byte
	err := p.db.QueryRowContext(ctx, getSQL, key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return data, err
}

func (p postgres) put(ctx context.Context, key string, data []byte, ttl time.Duration, tags []string) error {
	encoded, err := json.Marshal(tags)
	if err != nil {
		return err
	}
	micros := 1 + (ttl - 1).Microseconds()
	_, err = p.db.ExecContext(ctx, putSQL, key, data, string(encoded), micros)
	return err
}

func (p postgres) remove(ctx context.Context, key string) error {
	_, err := p.db.ExecContext(ctx, removeSQL, key)
	return err
}

func (p postgres) invalidate(ctx context.Context, tags []string) error {
	encoded, err := json.Marshal(tags)
	if err != nil {
		return err
	}
	_, err = p.db.ExecContext(ctx, invalidateSQL, string(encoded))
	return err
}

func (p postgres) prune(ctx context.Context) (int64, error) {
	result, err := p.db.ExecContext(ctx, pruneSQL)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
