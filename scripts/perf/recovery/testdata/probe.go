// Compiled in a disposable module so the framework has no database driver dependency.
package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"shanraq.com/jethttp"
	"shanraq.com/postgres"
)

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func probe(addr, path string) int {
	c, err := net.DialTimeout("tcp", addr, time.Second)
	check(err)
	defer c.Close()
	check(c.SetDeadline(time.Now().Add(2 * time.Second)))
	_, err = fmt.Fprintf(c, "GET /%s/1 HTTP/1.1\r\nHost: example.test\r\nConnection: close\r\n\r\n", path)
	check(err)
	data, err := io.ReadAll(io.LimitReader(c, 4096))
	check(err)
	header, body, ok := strings.Cut(string(data), "\r\n\r\n")
	if ok && strings.HasPrefix(header, "HTTP/1.1 200 ") && body == "1" {
		return 200
	}
	if ok && strings.HasPrefix(header, "HTTP/1.1 503 ") {
		if body != `{"error":"unavailable"}` {
			panic("unexpected failure response")
		}
		return 503
	}
	panic("unexpected HTTP response")
}

func newPool(ctx context.Context, capacity int32) *pgxpool.Pool {
	cfg, err := pgxpool.ParseConfig("host=db user=bench dbname=bench sslmode=disable connect_timeout=1")
	check(err)
	cfg.ConnConfig.Password = os.Getenv("POSTGRES_PASSWORD")
	cfg.MaxConns = capacity
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	check(err)
	return pool
}

func main() {
	faults := false
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "--serve":
			serveLoad()
			return
		case "--client":
			generateLoad()
			return
		case "--faults":
			faults = true
		default:
			panic("unknown role")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	pool := newPool(ctx, 2)
	defer pool.Close()
	gate, err := postgres.NewGate(2, 0, 0)
	check(err)
	sql := "SELECT 1"
	if faults {
		_, err := pool.Exec(ctx, "CREATE TABLE markers (id integer PRIMARY KEY)")
		check(err)
		sql = "SELECT id FROM markers WHERE id=1"
	}
	query := gate.Middleware(func(ctx context.Context, _ jethttp.Input) jethttp.Reply {
		if faults {
			// Return a controlled 503 before the outer JetHTTP request expires.
			var release context.CancelFunc
			ctx, release = context.WithTimeout(ctx, 200*time.Millisecond)
			defer release()
		}
		var value int
		if err := pool.QueryRow(ctx, sql).Scan(&value); err != nil {
			return jethttp.JSON(503, map[string]string{"error": "unavailable"})
		}
		return jethttp.JSON(200, value)
	})
	health := func(context.Context, jethttp.Input) jethttp.Reply { return jethttp.JSON(200, 1) }
	routes := append(jethttp.Resource{Get: query}.Routes("/db"), jethttp.Resource{Get: health}.Routes("/health")...)
	s, err := jethttp.New(jethttp.Config{Host: "example.test", AllowAnonymous: true, RequestTimeout: 500 * time.Millisecond, MaxInFlight: 2}, routes)
	check(err)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	check(err)
	done := make(chan error, 1)
	run, stop := context.WithCancel(ctx)
	defer stop()
	go func() { done <- s.Run(run, ln, time.Second) }()
	addr := ln.Addr().String()
	if faults {
		checkFaults(ctx, addr, pool)
	} else {
		checkRestart(ctx, addr)
	}
	stop()
	check(<-done)
	if stats := gate.Stats(); stats.Active != 0 || stats.Waiting != 0 || pool.Stat().AcquiredConns() != 0 {
		panic("database capacity not released")
	}
	fmt.Println("recovered")
}

func checkRestart(ctx context.Context, addr string) {
	var healthy, failed, restored int
	for restored < 100 {
		check(ctx.Err())
		if probe(addr, "health") != 200 {
			panic("health route unavailable")
		}
		status := probe(addr, "db")
		switch {
		case status == 503:
			if healthy < 10 || restored > 0 {
				panic("unexpected database failure")
			}
			failed++
			if failed == 10 {
				fmt.Println("unavailable")
			}
		case failed == 0:
			healthy++
			if healthy == 10 {
				fmt.Println("ready")
			}
		case failed < 10:
			panic("database recovered before stop was confirmed")
		default:
			restored++
		}
		time.Sleep(25 * time.Millisecond)
	}
	fmt.Printf("database checks before=%d unavailable=%d after=%d health=%d\n", healthy, failed, restored, healthy+failed+restored)
}
