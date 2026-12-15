package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"shanraq.com/readhttp"
)

// Both endpoints use the same monotonic clock. Each query identifies a
// single sample. Client trace hooks may run on transport goroutines.
type phases struct {
	start, end                int64
	conn, enter, leave, first atomic.Int64
}

func BenchmarkReadTail(b *testing.B) {
	for _, workers := range []int{8, 128} {
		for _, shared := range []bool{true, false} {
			mode := "Dedicated"
			if shared {
				mode = "Shared"
			}
			b.Run(fmt.Sprintf("%s/%d", mode, workers), func(b *testing.B) {
				traceRead(b, workers, shared)
			})
		}
	}
}

func traceRead(b *testing.B, workers int, shared bool) {
	// Go probes the benchmark with one operation before the full batch.
	// Do not open sockets for workers with no requests in that probe.
	workers = min(workers, b.N)
	base := time.Now()
	now := func() int64 { return time.Since(base).Nanoseconds() }
	samples := make([]phases, b.N)
	routes := shanraqRoutes(nil)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery == "" {
			routes.ServeHTTP(w, r)
			return
		}
		id, err := strconv.Atoi(r.URL.RawQuery)
		if err != nil || id < 0 || id >= len(samples) {
			http.Error(w, "invalid trace index", 400)
			return
		}
		p := &samples[id]
		p.enter.Store(now())
		routes.ServeHTTP(w, r)
		p.leave.Store(now())
	})
	cases, stop, err := start(target{"Read", &readhttp.Server{Handler: h}, []workload{lookup}})
	if err != nil {
		b.Fatal(err)
	}
	defer stop()
	newClient := func() *http.Client {
		return &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: workers, DisableCompression: true}, Timeout: 5 * time.Second}
	}
	common := newClient()
	defer common.CloseIdleConnections()
	var ready, done sync.WaitGroup
	ready.Add(workers)
	startRun := make(chan struct{})
	ctx, cancel := context.WithCancelCause(b.Context())
	defer cancel(nil)
	for k := range workers {
		done.Go(func() {
			c := cases[0]
			client := common
			if !shared {
				client = newClient()
				defer client.CloseIdleConnections()
			}
			for range 4 {
				if err := c.request(ctx, client); err != nil {
					cancel(err)
					break
				}
			}
			ready.Done()
			<-startRun
			for i := k; i < len(samples) && ctx.Err() == nil; i += workers {
				p := &samples[i]
				trace := &httptrace.ClientTrace{
					GotConn:              func(httptrace.GotConnInfo) { p.conn.Store(now()) },
					GotFirstResponseByte: func() { p.first.Store(now()) },
				}
				one := c
				one.url += "?" + strconv.Itoa(i)
				traced := httptrace.WithClientTrace(ctx, trace)
				p.start = now()
				err := one.request(traced, client)
				p.end = now()
				if err != nil {
					cancel(err)
					return
				}
			}
		})
	}
	ready.Wait()
	b.ResetTimer()
	close(startRun)
	done.Wait()
	b.StopTimer()
	if err := context.Cause(ctx); err != nil {
		b.Fatal(err)
	}
	// Phase percentiles are independent and cannot be added together.
	values := make([]int64, len(samples))
	for i, phase := range []string{"client", "request", "handler", "response", "body", "total"} {
		for j := range samples {
			s := &samples[j]
			points := [...]int64{s.start, s.conn.Load(), s.enter.Load(), s.leave.Load(), s.first.Load(), s.end}
			if !slices.IsSorted(points[:]) {
				b.Fatalf("invalid timestamps: %v", points)
			}
			if i == 5 {
				values[j] = s.end - s.start
			} else {
				values[j] = points[i+1] - points[i]
			}
		}
		slices.Sort(values)
		b.ReportMetric(float64(values[(len(values)*99-1)/100])/1e3, phase+"-p99-us")
	}
}
