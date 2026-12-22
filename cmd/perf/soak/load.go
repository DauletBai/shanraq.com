package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"sync"
	"time"

	"shanraq.com/observe"
)

const (
	interval = 5 * time.Second
	maxLag   = 10 * time.Millisecond
)

var (
	bufferedRequest = []byte("GET /data HTTP/1.1\r\nHost: test\r\nAccept: application/json\r\n\r\n")
	bufferedBody    = []byte(`"` + string(expected[:bufferedSize-2]) + `"`)
	items           = [...]struct {
		path          string
		request, body []byte
	}{
		{"/items/42", []byte("GET /items/42 HTTP/1.1\r\nHost: test\r\nAccept: application/json\r\n\r\n"), []byte(`{"id":"42","available":true}`)},
		{"/items/73", []byte("GET /items/73 HTTP/1.1\r\nHost: test\r\nAccept: application/json\r\n\r\n"), []byte(`{"id":"73","available":false}`)},
	}
	textRequest  = []byte("GET /text HTTP/1.1\r\nHost: test\r\n\r\n")
	smallRequest = []byte("GET /small HTTP/1.1\r\nHost: test\r\n\r\n")
	largeRequest = []byte("GET /large HTTP/1.1\r\nHost: test\r\n\r\n")
	expected     = bytes.Repeat([]byte("x"), largeSize)
)

type client struct {
	net.Conn
	cc       *http.ClientConn
	reader   *bufio.Reader
	buf      []byte
	finished time.Time // Last verified completion on this worker, including prior windows.
}

func rawOpener(dial func(context.Context) (net.Conn, error)) func(context.Context) (client, error) {
	return func(ctx context.Context) (client, error) {
		conn, err := dial(ctx)
		if err != nil {
			return client{}, err
		}
		return client{Conn: conn, reader: bufio.NewReader(conn)}, nil
	}
}

func (c client) close() {
	if c.cc != nil {
		c.cc.Close()
	} else {
		c.Conn.Close()
	}
}

func (cfg config) request(ctx context.Context, c client, slot int) error {
	path, req, want := "/small", smallRequest, expected[:128]
	if cfg.BufferedJSON {
		path, req, want = "/data", bufferedRequest, bufferedBody
	} else if cfg.JSON {
		// Alternate IDs for each worker, even with an even worker count.
		it := items[(slot/cfg.Workers+slot%cfg.Workers)%len(items)]
		path, req, want = it.path, it.request, it.body
	} else if cfg.Text {
		path, req, want = "/text", textRequest, expected[:textSize]
	} else if cfg.large(slot) {
		path, req, want = "/large", largeRequest, expected
	}
	var resp *http.Response
	var err error
	if c.cc == nil {
		if _, err = c.Write(req); err != nil {
			return err
		}
		resp, err = http.ReadResponse(c.reader, nil)
	} else {
		r, e := http.NewRequestWithContext(ctx, "GET", "https://test"+path, nil)
		if e != nil {
			return e
		}
		if cfg.JSON {
			r.Header.Set("Accept", "application/json")
		}
		resp, err = c.cc.RoundTrip(r)
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if c.cc != nil && (resp.TLS == nil || resp.TLS.NegotiatedProtocol != cfg.alpn() || resp.ProtoMajor != cfg.major()) {
		return fmt.Errorf("unexpected negotiated protocol %s", resp.Proto)
	}
	if resp.StatusCode != 200 || resp.ContentLength != int64(len(want)) {
		return fmt.Errorf("unexpected HTTP %d, length %d", resp.StatusCode, resp.ContentLength)
	}
	if (cfg.BufferedJSON || (cfg.JSON && cfg.Protocol != "")) && (resp.Header.Get("X-Request-ID") == "" || resp.Header.Get("X-Content-Type-Options") != "nosniff") {
		return errors.New("missing monitored headers")
	}
	if (cfg.JSON || cfg.BufferedJSON) && resp.Header.Get("Content-Type") != "application/json" {
		return fmt.Errorf("unexpected JSON content type")
	}
	body := c.buf[:len(want)]
	if _, err := io.ReadFull(resp.Body, body); err != nil {
		return err
	}
	if c.cc != nil {
		// Read through END_STREAM before considering the worker available.
		var extra [1]byte
		if n, err := io.ReadFull(resp.Body, extra[:]); n != 0 || err != io.EOF {
			return fmt.Errorf("invalid end of response: %d bytes, %v", n, err)
		}
	}
	if !bytes.Equal(body, want) {
		return fmt.Errorf("incorrect response body")
	}
	return nil
}

type transfer struct{ lag, rtt time.Duration }

type batch struct {
	warmup  bool
	start   time.Time
	slots   []transfer
	tails   []tailStats     // One writer per worker.
	scratch []time.Duration // Used only by the collector.
	done    sync.WaitGroup
}

func (cfg config) due(i int) time.Duration {
	return time.Duration(int64(i) * int64(time.Second) / int64(cfg.Rate))
}

// Keep the original absolute arrival time. Yield to other runnable work
// during the optional final interval instead of dispatching early.
func (cfg config) waitUntil(due time.Time) (time.Time, error) {
	if cfg.Nanosleep {
		return linuxWait(due)
	}
	time.Sleep(time.Until(due) - cfg.Lead)
	now := time.Now()
	for now.Before(due) {
		runtime.Gosched()
		now = time.Now()
	}
	return now, nil
}

var errLinuxTimer = errors.New("-nanosleep requires a Linux generator")

func (cfg config) send(ctx context.Context, c *client, w int, b *batch) error {
	var tail tailStats
	until := b.start.Add(interval + 5*time.Second)
	if c.cc != nil {
		// A socket deadline would interrupt unrelated HTTP/2 streams.
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, until)
		defer cancel()
	} else if err := c.SetDeadline(until); err != nil {
		return err
	}
	for i := w; i < len(b.slots); i += cfg.Workers {
		if err := ctx.Err(); err != nil {
			return err
		}
		due := b.start.Add(cfg.due(i))
		start, err := cfg.waitUntil(due)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		lag := start.Sub(due)
		// Never move later arrivals forward or build an unbounded backlog.
		if lag >= maxLag {
			b.slots[i] = transfer{lag: lag}
			if c.finished.Sub(due) >= maxLag {
				tail.MissedBusy++
			}
			continue
		}
		if err := cfg.request(ctx, *c, i); err != nil {
			return err
		}
		done := time.Now()
		rtt := done.Sub(start)
		b.slots[i] = transfer{lag, rtt}
		if lag+rtt >= 2*time.Millisecond {
			tail.record(max(0, c.finished.Sub(due)), lag, rtt)
		}
		c.finished = done
	}
	b.tails[w] = tail
	return nil
}

func (cfg config) large(i int) bool {
	// Rotate the large slot after each pass through full groups of 16.
	groups := max(1, cfg.Workers/16)
	return cfg.Mixed && i%16 == (i/16/groups)%16
}

func (cfg config) measure(parent context.Context, addr string, sample func() (snapshot, error), report *report) error {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	return cfg.runLoad(parent, rawOpener(func(ctx context.Context) (net.Conn, error) { return dialer.DialContext(ctx, "tcp4", addr) }), sample, report)
}

func (cfg config) runLoad(parent context.Context, open func(context.Context) (client, error), sample func() (snapshot, error), report *report) error {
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
	preflight := cfg.phase(true)
	preflight.Mixed = false // Always start mixed connections with a small response.
	sockets := make([]client, cfg.sockets())
	for w := range cfg.Workers {
		idx := w % len(sockets)
		if w < len(sockets) {
			startDial := time.Now()
			socket, err := open(ctx)
			if err != nil {
				return err
			}
			if w == 0 {
				report.ConnectUS = micros(time.Since(startDial))
			}
			sockets[idx] = socket
			defer socket.close()
			defer context.AfterFunc(ctx, socket.close)()
		}
		c := sockets[idx]
		size := 128
		if cfg.Mixed {
			size = largeSize
		} else if cfg.BufferedJSON {
			size = bufferedSize
		} else if preflight.Text {
			size = textSize
		}
		c.buf = make([]byte, size)
		if w < len(sockets) {
			if c.cc == nil {
				if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
					return err
				}
			}
			probe, stop := context.WithTimeout(ctx, 5*time.Second)
			start := time.Now()
			err := preflight.request(probe, c, w)
			elapsed := time.Since(start)
			stop()
			if err != nil {
				return err
			}
			if w == 0 {
				report.FirstUS = micros(elapsed)
			}
		}
		ch := make(chan *batch, 2)
		jobs[w] = ch
		workers.Go(func() {
			for b := range ch {
				if err := cfg.phase(b.warmup).send(ctx, &c, w, b); err != nil {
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
		ring[i].tails = make([]tailStats, cfg.Workers)
	}
	before, err := sample()
	if err != nil {
		return err
	}
	report.ServerProcs = before.Procs
	var probe observe.SchedulerProbe
	probe.Sample()
	cpu := processCPU()
	origin := time.Now().Add(20 * time.Millisecond)
	queue := func(n int) {
		b := &ring[n%len(ring)]
		b.warmup = n == 0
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
		if after.UpstreamDials < before.UpstreamDials || after.Allocated < before.Allocated || after.Objects < before.Objects || after.Cycles < before.Cycles {
			return fmt.Errorf("server counters reset during measurement")
		}
		clientStats := probe.Sample()
		nextCPU := processCPU()
		if n+2 <= cfg.Windows {
			queue(n + 2)
		}
		analysisStart := time.Now()
		result := cfg.summarize(b, before, after)
		result.AnalysisUS = micros(time.Since(analysisStart))
		result.ClientScheduler = clientStats
		if cpu >= 0 && nextCPU >= cpu {
			result.ClientCPUUS = micros(nextCPU - cpu)
		}
		cpu = nextCPU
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

// Keep the phase on the batch. Workers can cross the warmup boundary while
// the previous window is still being sampled.
func (cfg config) phase(warmup bool) config {
	if cfg.Burst {
		cfg.Text = warmup
	}
	return cfg
}
