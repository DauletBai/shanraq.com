package main

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"shanraq.com/jethttp"
)

const poolSize = 16

// Hold every session until both paths are warm. All timed queries must
// reuse those sessions, including the explicitly named statements.
func warmPool(ctx context.Context, pool *pgxpool.Pool, warm func(*pgxpool.Conn)) {
	for range poolSize {
		conn, err := pool.Acquire(ctx)
		check(err)
		defer conn.Release()
		warm(conn)
	}
}

func grid(run func(round, clients int, reverse bool)) {
	sizes := [...]int{8, 32, 64, 128}
	for round := range 4 {
		for i := range sizes {
			run(round, sizes[(round+i)%len(sizes)], round == 1 || round == 2)
		}
	}
}

func fixedLimit() *jethttp.AdaptiveLimit {
	g, err := jethttp.NewAdaptiveLimit(128, 128, 10*time.Millisecond)
	check(err)
	return g
}

func databaseGrid(ctx context.Context, control *channel) {
	pool := newPool(ctx, poolSize)
	defer pool.Close()
	_, err := pool.Exec(ctx, "CREATE TABLE records (id bigserial PRIMARY KEY, value integer NOT NULL)")
	check(err)
	names := statements{"bench_insert", "bench_get", "bench_update", "bench_delete"}
	warmPool(ctx, pool, func(c *pgxpool.Conn) {
		for i, q := range queries {
			_, err := c.Conn().Prepare(ctx, names[i], q)
			check(err)
		}
		tx, err := c.Begin(ctx)
		check(err)
		for _, sql := range []statements{queries, names} {
			var r record
			check(tx.QueryRow(ctx, sql[0], 1).Scan(&r.ID, &r.Value))
			check(tx.QueryRow(ctx, sql[1], r.ID).Scan(&r.ID, &r.Value))
			check(tx.QueryRow(ctx, sql[2], r.ID, 2).Scan(&r.ID, &r.Value))
			_, err = tx.Exec(ctx, sql[3], r.ID)
			check(err)
		}
		check(tx.Rollback(ctx))
	})
	grid(func(round, n int, reverse bool) {
		crudTrial(ctx, control, nil, fixedLimit(), fmt.Sprintf("memory,%d,control", round), n, 5, queries)
		for _, named := range []bool{reverse, !reverse} {
			policy, sql := "cached", queries
			if named {
				policy, sql = "named", names
			}
			crudTrial(ctx, control, pool, fixedLimit(), fmt.Sprintf("postgres,%d,%s", round, policy), n, 5, sql)
			if pool.Stat().NewConnsCount() != poolSize {
				panic("pool churn")
			}
		}
	})
}
