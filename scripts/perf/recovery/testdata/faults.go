package main

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Keep the listener, gate and pool alive across all three failure modes.
func checkFaults(ctx context.Context, addr string, pool *pgxpool.Pool) {
	for i, fault := range []string{"stop", "pause", "crash"} {
		// Commit only outside the outage. No retry of ambiguous writes.
		_, err := pool.Exec(ctx, "INSERT INTO markers (id) VALUES ($1)", i+1)
		check(err)
		result := observeFault(ctx, addr, fault)
		rows, err := pool.Query(ctx, "SELECT id FROM markers ORDER BY id")
		check(err)
		var n int
		for rows.Next() {
			var id int
			check(rows.Scan(&id))
			n++
			if id != n {
				panic("unexpected committed marker")
			}
		}
		check(rows.Err())
		if n != i+1 {
			panic("missing committed marker")
		}
		fmt.Printf("fault=%s before=%d unavailable=%d after=%d health=%d health_during=%d health_max_us=%d outage_ms=%d markers=%d\n",
			fault, result.before, result.failed, result.after, result.health, result.during, result.worst.Microseconds(), result.outage.Milliseconds(), n)
	}
}

type faultResult struct {
	before, failed, after int
	health, during        int64
	worst, outage         time.Duration
}

func observeFault(ctx context.Context, addr, fault string) faultResult {
	var r faultResult
	var health atomic.Int64
	stop, done := make(chan struct{}), make(chan struct{})
	// Do not let a blocked SELECT suppress health samples during a pause.
	go func() {
		defer close(done)
		tick := time.NewTicker(25 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				start := time.Now()
				if probe(addr, "health") != 200 {
					panic("health route unavailable")
				}
				r.worst = max(r.worst, time.Since(start))
				health.Add(1)
			}
		}
	}()
	var firstFailure time.Time
	var atFailure int64
	for r.after < 100 {
		check(ctx.Err())
		status := probe(addr, "db")
		switch {
		case status == 503:
			if r.before < 10 || r.after != 0 {
				panic("unexpected database failure")
			}
			r.failed++
			if r.failed == 1 {
				firstFailure = time.Now()
				atFailure = health.Load()
			}
			if r.failed == 10 {
				fmt.Println("unavailable-" + fault)
			}
		case r.failed == 0:
			r.before++
			if r.before == 10 {
				fmt.Println("ready-" + fault)
			}
		case r.failed < 10:
			panic("premature database recovery")
		default:
			if r.after == 0 {
				r.outage = time.Since(firstFailure)
				r.during = health.Load() - atFailure
				if r.during == 0 {
					panic("no health response during database outage")
				}
			}
			r.after++
		}
		time.Sleep(25 * time.Millisecond)
	}
	close(stop)
	<-done
	r.health = health.Load()
	return r
}
