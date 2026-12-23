package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// check reads one fixed-length response from the local JetHTTP listener.
// A redirect, reconnect, malformed frame or incorrect payload invalidates the run.
func (c activeCase) check(r *textproto.Reader, scratch []byte) error {
	line, err := r.ReadLine()
	if err != nil {
		return err
	}
	if !strings.HasPrefix(line, "HTTP/1.1 200 ") {
		return fmt.Errorf("unexpected status %q", line)
	}
	h, err := r.ReadMIMEHeader()
	if err != nil {
		return err
	}
	media, _, _ := strings.Cut(h.Get("Content-Type"), ";")
	if len(h.Values("Content-Length")) != 1 || len(h.Values("Transfer-Encoding")) != 0 || len(h.Values("Content-Type")) != 1 || media != c.media || strings.EqualFold(h.Get("Connection"), "close") {
		return fmt.Errorf("unexpected response headers %v", h)
	}
	size, err := strconv.Atoi(h.Get("Content-Length"))
	if err != nil || size < 1 || size > len(scratch) {
		return fmt.Errorf("invalid response length %q", h.Get("Content-Length"))
	}
	if _, err := io.ReadFull(r.R, scratch[:size]); err != nil {
		return err
	}
	if string(bytes.TrimSpace(scratch[:size])) != c.want {
		return fmt.Errorf("incorrect %s payload", media)
	}
	return nil
}

type sample struct {
	RPS float64 `json:"rps"`
	P50 float64 `json:"p50_us"`
	P95 float64 `json:"p95_us"`
	P99 float64 `json:"p99_us"`
}

func summarize(latency []time.Duration, elapsed time.Duration) sample {
	slices.Sort(latency)
	percentile := func(p int) float64 {
		i := (len(latency)*p+99)/100 - 1
		return float64(latency[i]) / float64(time.Microsecond)
	}
	return sample{float64(len(latency)) / elapsed.Seconds(), percentile(50), percentile(95), percentile(99)}
}

// Each worker has one outstanding request. All workers finish warming their
// connections before timing starts. A bad response invalidates the entire run.
func (c activeCase) measure(parent context.Context, cfg settings) (sample, error) {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	durations := make([]time.Duration, cfg.Requests)
	var ready, done sync.WaitGroup
	begin := make(chan struct{})
	// Close outside the timed interval, after the last verified response.
	conns := make([]net.Conn, cfg.Workers)
	defer func() {
		for _, conn := range conns {
			if conn != nil {
				conn.Close()
			}
		}
	}()
	ready.Add(cfg.Workers)
	for worker := range cfg.Workers {
		done.Go(func() {
			dialer := net.Dialer{Timeout: 5 * time.Second}
			conn, err := dialer.DialContext(ctx, "tcp4", c.address)
			if err != nil {
				cancel(err)
				ready.Done()
				return
			}
			conns[worker] = conn
			r := textproto.NewReader(bufio.NewReader(conn))
			var scratch [1024]byte
			request := func() error {
				if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
					return err
				}
				if _, err := conn.Write(c.request); err != nil {
					return err
				}
				return c.check(r, scratch[:])
			}
			for i := worker; i < cfg.Warmup && ctx.Err() == nil; i += cfg.Workers {
				if err := request(); err != nil {
					cancel(err)
				}
			}
			ready.Done()
			<-begin
			for i := worker; i < cfg.Requests && ctx.Err() == nil; i += cfg.Workers {
				start := time.Now()
				err := request()
				durations[i] = time.Since(start)
				if err != nil {
					cancel(err)
					return
				}
			}
		})
	}
	ready.Wait()
	start := time.Now()
	close(begin)
	done.Wait()
	elapsed := time.Since(start)
	if err := context.Cause(ctx); err != nil {
		return sample{}, fmt.Errorf("%s: %w", c.name, err)
	}
	return summarize(durations, elapsed), nil
}
