package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"shanraq.com/jethttp"
)

// The load generator has no database credentials. One out-of-band TCP
// stream coordinates phase boundaries without traffic during measurements.
type channel struct {
	send        *json.Encoder
	recv        *json.Decoder
	admissionNS atomic.Int64
}

type phaseJob struct {
	Label               string
	Port, Rate, Seconds int // Rate is arrivals/s for overload and worker count for sustained CRUD.
	Before              jethttp.AdaptiveStats
}

func connect(c net.Conn) *channel {
	check(c.SetDeadline(time.Now().Add(6 * time.Minute)))
	return &channel{send: json.NewEncoder(c), recv: json.NewDecoder(c)}
}

type result struct {
	jethttp.AdaptiveStats
	Acquires, Empty, AcquireNS, WaitNS int64
	AdmissionNS                        int64
}

const poolColumns = ",acquires,empty_acquires,acquire_ns,empty_wait_ns"

func (r result) printPool() {
	fmt.Printf(",%d,%d,%d,%d", r.Acquires, r.Empty, r.AcquireNS, r.WaitNS)
}

func (c *channel) phase(port int, label string, g *jethttp.AdaptiveLimit, rate, seconds int, pool *pgxpool.Pool) {
	var before *pgxpool.Stat
	if pool != nil {
		before = pool.Stat()
	}
	check(c.send.Encode(phaseJob{label, port, rate, seconds, g.Stats()}))
	var ack string
	check(c.recv.Decode(&ack))
	if crudMode && (detailed || batchMode) {
		if ack != "warm" {
			panic("expected warm-up barrier")
		}
		if pool != nil {
			before = pool.Stat()
		}
		c.admissionNS.Store(0)
		check(c.send.Encode("start"))
		check(c.recv.Decode(&ack))
	}
	if ack != "done" {
		panic("invalid phase acknowledgement")
	}
	r := result{AdaptiveStats: g.Stats(), AdmissionNS: c.admissionNS.Load()}
	if pool != nil {
		after := pool.Stat()
		r.Acquires = after.AcquireCount() - before.AcquireCount()
		r.Empty = after.EmptyAcquireCount() - before.EmptyAcquireCount()
		r.AcquireNS = (after.AcquireDuration() - before.AcquireDuration()).Nanoseconds()
		r.WaitNS = (after.EmptyAcquireWaitTime() - before.EmptyAcquireWaitTime()).Nanoseconds()
		if after.CanceledAcquireCount() != before.CanceledAcquireCount() || after.AcquiredConns() != before.AcquiredConns() {
			panic("canceled or unreleased connection")
		}
	}
	check(c.send.Encode(r))
}

func serveTrial(ctx context.Context, routes []jethttp.Endpoint, runTrial func(int), middleware ...jethttp.Middleware) {
	s, err := jethttp.New(jethttp.Config{Host: "example.test", AllowAnonymous: true, RequestTimeout: 500 * time.Millisecond}, routes, middleware...)
	check(err)
	ln, err := net.Listen("tcp4", ":0")
	check(err)
	done := make(chan error, 1)
	run, stop := context.WithCancel(ctx)
	defer stop()
	go func() { done <- s.Run(run, ln, time.Second) }()
	port := ln.Addr().(*net.TCPAddr).Port
	runTrial(port)
	stop()
	check(<-done)
}

func (c *channel) finish() result {
	check(c.send.Encode("done"))
	var after result
	check(c.recv.Decode(&after))
	return after
}

var scheduleMode = mode == "db-schedule"
var batchMode = scheduleMode || mode == "db-batch"
var detailed = predict || mode == "db-grid"
var crudMode = os.Getenv("JET_SUITE") == "sustained"

func serveLoad() {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{Port: 9000})
	check(err)
	check(ln.SetDeadline(time.Now().Add(30 * time.Second)))
	fmt.Println("ready")
	c, err := ln.Accept()
	check(err)
	ln.Close()
	defer c.Close()
	control := connect(c)
	if crudMode {
		sustained(ctx, control)
	} else {
		overload(ctx, control)
	}
	check(control.send.Encode(phaseJob{}))
}

func generateLoad() {
	c, err := net.DialTimeout("tcp4", "api:9000", 5*time.Second)
	check(err)
	defer c.Close()
	control := connect(c)
	host := c.RemoteAddr().(*net.TCPAddr).IP.String()
	if crudMode {
		fmt.Print("profile,round,policy,connections,seconds,cycles,ops_s,cycle_p99_us,cycle_p999_us,increases,decreases")
		if detailed {
			fmt.Print(",sample_cycles,post_p99_us,get_p99_us,put_p99_us,delete_p99_us" + poolColumns)
		} else if batchMode {
			fmt.Print(poolColumns)
			if scheduleMode {
				fmt.Print(",admission_ns")
			}
		}
		fmt.Println()
	} else {
		fmt.Print("profile,round,policy,phase,offered,ok,refused,within_12ms,p99_us,p999_us,health,limit,increases,decreases,send_p99_us")
		if !spikes {
			fmt.Print(",refused_first_250ms,first_100_ms")
		}
		fmt.Println(",refused_at_max,admitted_after_wait,rejected_by_prediction" + poolColumns)
	}
	var client *loadClient
	for {
		var job phaseJob
		check(control.recv.Decode(&job))
		addr := net.JoinHostPort(host, strconv.Itoa(job.Port))
		if client != nil && (client.addr != addr || job.Label == "") {
			close(client.idle)
			for conn := range client.idle {
				conn.Close()
			}
			client = nil
		}
		if job.Label == "" {
			return
		}
		if crudMode {
			control.measureCRUD(addr, job)
			continue
		}
		if client == nil {
			client = &loadClient{addr: addr, idle: make(chan net.Conn, 32)}
		}
		control.measure(client, job)
	}
}
