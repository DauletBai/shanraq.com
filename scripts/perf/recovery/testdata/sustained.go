package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"shanraq.com/jethttp"
	"shanraq.com/resource/store"
)

type record struct {
	ID    int64
	Value int
}

type statements [4]string

var queries = statements{
	"INSERT INTO records(value) VALUES($1) RETURNING id, value",
	"SELECT id, value FROM records WHERE id=$1",
	"UPDATE records SET value=$2 WHERE id=$1 RETURNING id, value",
	"DELETE FROM records WHERE id=$1",
}

type table struct {
	pool    *pgxpool.Pool
	queries statements
}

func (d table) List(ctx context.Context, after int64, limit int) ([]record, error) {
	rows, err := d.pool.Query(ctx, "SELECT id, value FROM records WHERE id > $1 ORDER BY id LIMIT $2", after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []record
	for rows.Next() {
		var rec record
		if err := rows.Scan(&rec.ID, &rec.Value); err != nil {
			return nil, err
		}
		result = append(result, rec)
	}
	return result, rows.Err()
}

func (d table) Get(ctx context.Context, id int64) (r record, err error) {
	err = d.pool.QueryRow(ctx, d.queries[1], id).Scan(&r.ID, &r.Value)
	return
}

func (d table) Create(ctx context.Context, v int) (r record, err error) {
	err = d.pool.QueryRow(ctx, d.queries[0], v).Scan(&r.ID, &r.Value)
	return
}

func (d table) Update(ctx context.Context, id int64, v int) (r record, err error) {
	err = d.pool.QueryRow(ctx, d.queries[2], id, v).Scan(&r.ID, &r.Value)
	return
}

func (d table) Delete(ctx context.Context, id int64) error {
	tag, err := d.pool.Exec(ctx, d.queries[3], id)
	if err == nil && tag.RowsAffected() != 1 {
		return store.ErrNotFound
	}
	return err
}

func sustained(ctx context.Context, control *channel) {
	if batchMode {
		batchGrid(ctx, control)
		return
	}
	if mode == "db-grid" {
		databaseGrid(ctx, control)
		return
	}
	for _, profile := range []string{"memory", "postgres"} {
		var pool *pgxpool.Pool
		if profile == "postgres" {
			pool = newPool(ctx, 16)
			defer pool.Close()
			_, err := pool.Exec(ctx, "CREATE TABLE records (id bigserial PRIMARY KEY, value integer NOT NULL)")
			check(err)
		}
		trials(2, func(g *jethttp.AdaptiveLimit, suffix string) {
			seconds := 20
			if predict {
				seconds = 8
			}
			crudTrial(ctx, control, pool, g, profile+suffix, 8, seconds, queries)
		})
	}
}

func crudTrial(ctx context.Context, control *channel, pool *pgxpool.Pool, g *jethttp.AdaptiveLimit, label string, n, seconds int, sql statements) {
	var db store.Store[record, int]
	if pool != nil {
		_, err := pool.Exec(ctx, "TRUNCATE records RESTART IDENTITY")
		check(err)
		db = table{pool, sql}
	} else {
		db = store.NewMemory(func(id int64, v int) record { return record{id, v} })
	}
	routes := jethttp.CRUD(db, func(in jethttp.Input) (int, jethttp.Reply) {
		var v struct{ Value int }
		if json.Unmarshal(in.Body, &v) != nil || v.Value <= 0 {
			return 0, jethttp.JSON(400, "invalid value")
		}
		return v.Value, jethttp.Reply{}
	}).Routes("/records")
	serveTrial(ctx, routes, func(port int) {
		control.phase(port, label, g, n, seconds, pool)
	}, g.Middleware)
	rows, err := db.List(ctx, 0, 1)
	check(err)
	if len(rows) != 0 || (pool != nil && pool.Stat().AcquiredConns() != 0) {
		panic("unfinished CRUD work")
	}
}

// Each connection owns its records and reads back both versions. Fail on
// the first unexpected response, including a refusal. No request is retried.
type session struct {
	net.Conn
	reader *bufio.Reader
}

func (s session) request(method, path string, value, status int) record {
	payload := ""
	if value > 0 {
		body := fmt.Sprintf(`{"Value":%d}`, value)
		payload = fmt.Sprintf("Content-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
	} else {
		payload = "\r\n"
	}
	_, err := fmt.Fprintf(s, "%s %s HTTP/1.1\r\nHost: example.test\r\n%s", method, path, payload)
	check(err)
	line, err := s.reader.ReadString('\n')
	check(err)
	if !strings.HasPrefix(line, fmt.Sprintf("HTTP/1.1 %d ", status)) {
		panic(method + " " + path + " " + line)
	}
	size := 0
	for {
		line, err = s.reader.ReadString('\n')
		check(err)
		if line == "\r\n" {
			break
		}
		name, v, _ := strings.Cut(line, ":")
		if strings.EqualFold(name, "Content-Length") {
			size, err = strconv.Atoi(strings.TrimSpace(v))
			check(err)
		}
	}
	if size < 0 || size > 4096 || (status == 204) != (size == 0) {
		panic("invalid response length")
	}
	var r record
	if size > 0 {
		body := make([]byte, size)
		_, err = io.ReadFull(s.reader, body)
		check(err)
		check(json.Unmarshal(body, &r))
	}
	return r
}

// Sample every 16th measured cycle on the client. No per-query clock
// or instrumentation is added to the server.
type timings [4][]time.Duration

func (s session) cycle(v int, sample *timings) {
	request := func(index int, method, path string, value, status int) record {
		if sample == nil {
			return s.request(method, path, value, status)
		}
		start := time.Now()
		r := s.request(method, path, value, status)
		sample[index] = append(sample[index], time.Since(start))
		return r
	}
	check(s.SetDeadline(time.Now().Add(3 * time.Second)))
	r := request(0, "POST", "/records", v, 201)
	path := "/records/" + strconv.FormatInt(r.ID, 10)
	if r.ID <= 0 || r.Value != v || request(1, "GET", path, 0, 200) != r {
		panic("create mismatch")
	}
	r.Value++
	if request(2, "PUT", path, v+1, 200) != r || request(1, "GET", path, 0, 200) != r {
		panic("update mismatch")
	}
	request(3, "DELETE", path, 0, 204)
}

func (c *channel) measureCRUD(addr string, job phaseJob) {
	n := job.Rate
	samples := make([][]time.Duration, n)
	byMethod := make([]timings, n)
	var ready, workers sync.WaitGroup
	ready.Add(n)
	begin := make(chan struct{})
	var start time.Time
	for i := range n {
		workers.Go(func() {
			conn, err := net.DialTimeout("tcp4", addr, 2*time.Second)
			check(err)
			defer conn.Close()
			s := session{conn, bufio.NewReader(conn)}
			cycle := s.cycle
			if batchMode {
				cycle = s.transaction
			}
			cycle(i+1, nil)
			ready.Done()
			<-begin
			end := start.Add(time.Duration(job.Seconds) * time.Second)
			for v := i + 1 + n; time.Now().Before(end); v += n {
				at := time.Now()
				var sample *timings
				if detailed && len(samples[i])%16 == 0 {
					sample = &byMethod[i]
				}
				cycle(v, sample)
				samples[i] = append(samples[i], time.Since(at))
			}
		})
	}
	ready.Wait()
	if detailed || batchMode {
		check(c.send.Encode("warm"))
		var cmd string
		check(c.recv.Decode(&cmd))
		if cmd != "start" {
			panic("bad start command")
		}
	}
	start = time.Now()
	close(begin)
	workers.Wait()
	elapsed := time.Since(start)
	after := c.finish()
	times := slices.Concat(samples...)
	requests := 5
	if batchMode {
		requests = 1
	}
	if len(times) == 0 || after.Active != 0 || after.Waiting != 0 || after.Rejected != job.Before.Rejected || after.Admitted-job.Before.Admitted != uint64(requests*(len(times)+n)) {
		panic("CRUD admission mismatch")
	}
	slices.Sort(times)
	fmt.Printf("%s,%d,%.6f,%d,%.2f,%d,%d,%d,%d", job.Label, n, elapsed.Seconds(), len(times), float64(requests*len(times))/elapsed.Seconds(), percentile(times, 990), percentile(times, 999), after.Increases, after.Decreases)
	if detailed {
		var merged timings
		for _, worker := range byMethod {
			for k, values := range worker {
				merged[k] = append(merged[k], values...)
			}
		}
		fmt.Printf(",%d", len(merged[0]))
		for _, values := range merged {
			slices.Sort(values)
			fmt.Printf(",%d", percentile(values, 990))
		}
	}
	if detailed || batchMode {
		after.printPool()
		if scheduleMode {
			fmt.Printf(",%d", after.AdmissionNS)
		}
	}
	fmt.Println()
}
