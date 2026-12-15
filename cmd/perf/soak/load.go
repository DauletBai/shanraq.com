package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"shanraq.com/observe"
)

const (
	interval = 5 * time.Second
	maxLag   = 10 * time.Millisecond
)

var (
	textRequest  = []byte("GET /text HTTP/1.1\r\nHost: test\r\n\r\n")
	smallRequest = []byte("GET /small HTTP/1.1\r\nHost: test\r\n\r\n")
	largeRequest = []byte("GET /large HTTP/1.1\r\nHost: test\r\n\r\n")
	expected     = bytes.Repeat([]byte("x"), largeSize)
)

type client struct {
	net.Conn
	reader *bufio.Reader
	buf    []byte
}

func (c client) request(large, text bool) error {
	req, want := smallRequest, expected[:128]
	if text {
		req, want = textRequest, expected[:textSize]
	} else if large {
		req, want = largeRequest, expected
	}
	if _, err := c.Write(req); err != nil {
		return err
	}
	resp, err := http.ReadResponse(c.reader, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.ContentLength != int64(len(want)) {
		return fmt.Errorf("unexpected HTTP %d, length %d", resp.StatusCode, resp.ContentLength)
	}
	body := c.buf[:len(want)]
	if _, err := io.ReadFull(resp.Body, body); err != nil {
		return err
	}
	if !bytes.Equal(body, want) {
		return fmt.Errorf("incorrect response body")
	}
	return nil
}

type transfer struct{ lag, rtt time.Duration }

type batch struct {
	start   time.Time
	slots   []transfer
	scratch []time.Duration // Used only by the collector.
	done    sync.WaitGroup
}

func (cfg config) due(i int) time.Duration {
	return time.Duration(int64(i) * int64(time.Second) / int64(cfg.Rate))
}

func (cfg config) send(ctx context.Context, c client, w int, b *batch) error {
	if err := c.SetDeadline(b.start.Add(interval + 5*time.Second)); err != nil {
		return err
	}
	for i := w; i < len(b.slots); i += cfg.Workers {
		if err := ctx.Err(); err != nil {
			return err
		}
		due := b.start.Add(cfg.due(i))
		time.Sleep(time.Until(due))
		start := time.Now()
		lag := start.Sub(due)
		// Never move later arrivals forward or build an unbounded backlog.
		if lag >= maxLag {
			b.slots[i] = transfer{lag: lag}
			continue
		}
		if err := c.request(cfg.large(i), cfg.Text); err != nil {
			return err
		}
		b.slots[i] = transfer{lag, time.Since(start)}
	}
	return nil
}

func (cfg config) large(i int) bool {
	// Rotate the large slot after each pass through full groups of 16.
	groups := max(1, cfg.Workers/16)
	return cfg.Mixed && i%16 == (i/16/groups)%16
}

func (cfg config) measure(parent context.Context, addr string, sample func() (snapshot, error), report *report) error {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	var workers sync.WaitGroup
	jobs := make([]chan *batch, cfg.Workers)
	defer func() {
		for _, ch := range jobs {
			if ch != nil {
				close(ch)
			}
		}
		workers.Wait()
	}()
	for w := range cfg.Workers {
		dialer := net.Dialer{Timeout: 5 * time.Second}
		conn, err := dialer.DialContext(ctx, "tcp4", addr)
		if err != nil {
			return err
		}
		defer conn.Close()
		c := client{conn, bufio.NewReader(conn), make([]byte, largeSize)}
		if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return err
		}
		start := time.Now()
		if err := c.request(false, cfg.Text); err != nil {
			return err
		}
		if w == 0 {
			report.FirstUS = micros(time.Since(start))
		}
		ch := make(chan *batch, 2)
		jobs[w] = ch
		workers.Go(func() {
			for b := range ch {
				if err := cfg.send(ctx, c, w, b); err != nil {
					cancel(err)
				}
				b.done.Done()
			}
		})
	}
	// Queue the next window before the current one finishes. Sampling
	// and sorting the previous window must not pause the clients.
	var ring [3]batch
	size := cfg.Rate * int(interval/time.Second)
	scratch := make([]time.Duration, size)
	for i := range ring {
		ring[i].scratch = scratch
		ring[i].slots = make([]transfer, size)
	}
	before, err := sample()
	if err != nil {
		return err
	}
	report.ServerProcs = before.Procs
	var probe observe.SchedulerProbe
	probe.Sample()
	origin := time.Now().Add(20 * time.Millisecond)
	queue := func(n int) {
		b := &ring[n%len(ring)]
		b.start = origin.Add(time.Duration(n) * interval)
		b.done.Add(cfg.Workers)
		for _, ch := range jobs {
			ch <- b
		}
	}
	queue(0)
	queue(1)
	for n := 0; n <= cfg.Windows; n++ {
		b := &ring[n%len(ring)]
		b.done.Wait()
		if err := context.Cause(ctx); err != nil {
			return err
		}
		after, err := sample()
		if err != nil {
			return err
		}
		clientStats := probe.Sample()
		if n+2 <= cfg.Windows {
			queue(n + 2)
		}
		analysisStart := time.Now()
		result := cfg.summarize(b, before, after)
		result.AnalysisUS = micros(time.Since(analysisStart))
		result.ClientScheduler = clientStats
		result.ServerScheduler = after.Scheduler
		if n == 0 {
			report.Warmup = result
		} else {
			report.Windows = append(report.Windows, result)
		}
		fmt.Printf("%4d  %7d verified  %6d missed  p99 %8.1f µs  RTT p99 %8.1f µs  heap %5.1f MiB  GC %d\n",
			n, result.Verified, result.Missed, result.Total.P99, result.RTT.P99, float64(after.Heap)/(1<<20), result.GC)
		before = after
	}
	return context.Cause(ctx)
}
