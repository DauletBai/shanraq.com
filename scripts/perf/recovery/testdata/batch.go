package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"shanraq.com/jethttp"
	"shanraq.com/postgres"
)

// A client submits a single atomic job. No batching across users or requests.
const batchRows = 8

type writes struct {
	width                  int
	insert, update, remove string
}

func writePlan(width int) writes {
	pairs, err := postgres.BatchValues(width, 2)
	check(err)
	predicate := "id=$1"
	if width > 1 {
		predicate = "id=ANY($1::text::bigint[])"
	}
	return writes{width,
		"INSERT INTO items(id,value) VALUES " + pairs,
		"UPDATE items SET value=value+1 WHERE " + predicate,
		"DELETE FROM items WHERE " + predicate + " AND value=id+1",
	}
}

func (w writes) apply(ctx context.Context, tx pgx.Tx, job int) error {
	var pairs [2 * batchRows]any
	var ids [batchRows]int64
	var keys [batchRows]any
	for i := range ids {
		id := int64(job)*batchRows + int64(i)
		ids[i] = id
		pairs[2*i], pairs[2*i+1] = id, id
		if w.width == 1 {
			keys[i] = id
		}
	}
	if w.width > 1 {
		list, err := postgres.BatchIDs(ids[:])
		if err != nil {
			return err
		}
		keys[0] = list
	}
	args := keys[:batchRows/w.width]
	for _, stage := range []struct {
		sql    string
		args   []any
		stride int
	}{
		{w.insert, pairs[:], 2 * w.width},
		{w.update, args, 1},
		{w.remove, args, 1},
	} {
		for start := 0; start < len(stage.args); start += stage.stride {
			tag, err := tx.Exec(ctx, stage.sql, stage.args[start:start+stage.stride]...)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != int64(w.width) {
				return fmt.Errorf("unexpected affected rows: %d", tag.RowsAffected())
			}
		}
	}
	return nil
}

func (w writes) action(pool *pgxpool.Pool, control *channel, gate *postgres.Gate) jethttp.Action {
	return func(ctx context.Context, in jethttp.Input) jethttp.Reply {
		var input struct{ Value int }
		if json.Unmarshal(in.Body, &input) != nil || input.Value <= 0 {
			return jethttp.JSON(400, "invalid job")
		}
		// Measure admission in both arms. Include the gate wait in the HTTP
		// latency, but keep it separate from pgx pool acquisition time.
		var start time.Time
		if scheduleMode {
			start = time.Now()
		}
		execute := func() error {
			if scheduleMode {
				control.admissionNS.Add(time.Since(start).Nanoseconds())
			}
			return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return w.apply(ctx, tx, input.Value) })
		}
		var err error
		if gate == nil {
			err = execute()
		} else {
			err = gate.Do(ctx, execute)
		}
		if err != nil {
			fmt.Println("transaction failed", err)
			return jethttp.JSON(500, "transaction failed")
		}
		return jethttp.JSON(201, record{int64(input.Value), batchRows})
	}
}

func verifyEmpty(ctx context.Context, pool *pgxpool.Pool) {
	var count int
	check(pool.QueryRow(ctx, "SELECT count(*) FROM items").Scan(&count))
	if count != 0 || pool.Stat().AcquiredConns() != 0 || pool.Stat().NewConnsCount() != poolSize {
		panic("incomplete transaction or changed pool")
	}
}

func batchGrid(ctx context.Context, control *channel) {
	pool := newPool(ctx, poolSize)
	defer pool.Close()
	_, err := pool.Exec(ctx, "CREATE TABLE items(id bigint PRIMARY KEY,value bigint NOT NULL)")
	check(err)
	plans := [2]writes{writePlan(1), writePlan(batchRows)}
	warmPool(ctx, pool, func(c *pgxpool.Conn) {
		for _, w := range plans {
			tx, err := c.Begin(ctx)
			check(err)
			check(w.apply(ctx, tx, 1))
			check(tx.Rollback(ctx))
		}
	})
	// Force a constraint error after insertion, then verify the rollback.
	for _, w := range plans {
		broken := w
		broken.update = strings.Replace(w.update, "value=value+1", "value=NULL", 1)
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return broken.apply(ctx, tx, 1) })
		if e, ok := err.(interface{ SQLState() string }); !ok || e.SQLState() != "23502" {
			panic(fmt.Sprintf("expected NOT NULL failure: %v", err))
		}
		verifyEmpty(ctx, pool)
	}
	fmt.Println("verified rollback for both write plans")
	grid(func(round, n int, reverse bool) {
		for _, candidate := range []bool{reverse, !reverse} {
			_, err := pool.Exec(ctx, "TRUNCATE items")
			check(err)
			policy, w := "serial", plans[0]
			var gate *postgres.Gate
			if scheduleMode {
				policy, w = "direct", plans[1]
				if candidate {
					policy = "gate8"
					gate, err = postgres.NewGate(poolSize/2, 128, time.Second)
					check(err)
				}
			} else if candidate {
				policy, w = "set", plans[1]
			}
			g := fixedLimit()
			routes := jethttp.Resource{Create: w.action(pool, control, gate)}.Routes("/jobs")
			serveTrial(ctx, routes, func(port int) {
				control.phase(port, fmt.Sprintf("postgres,%d,%s", round, policy), g, n, 4, pool)
			}, g.Middleware)
			if gate != nil && gate.Stats() != (postgres.GateStats{}) {
				panic("unexpected gate refusal or unreleased permit")
			}
			verifyEmpty(ctx, pool)
		}
	})
}

func (s session) transaction(v int, _ *timings) {
	check(s.SetDeadline(time.Now().Add(3 * time.Second)))
	if s.request("POST", "/jobs", v, 201) != (record{int64(v), batchRows}) {
		panic("transaction mismatch")
	}
}
