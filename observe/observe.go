// Package observe records JetHTTP handler latency and response sizes.
package observe

import (
	"context"
	"log/slog"
	"runtime"
	"shanraq.com/jethttp"
	"shanraq.com/jethttp/web"
	"sync/atomic"
	"time"
)

// Options configures request logging. Server errors are always logged.
type Options struct {
	Logger    *slog.Logger
	AccessLog bool
}

// Monitor is shared by all handlers whose metrics should be aggregated.
type Monitor struct {
	next     atomic.Uint32
	logger   *slog.Logger
	access   bool
	counters counters
	extra    []counters
}

func New(opts Options) *Monitor {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	n := min(runtime.GOMAXPROCS(0), 32)
	return &Monitor{logger: opts.Logger, access: opts.AccessLog, extra: make([]counters, n-1)}
}
func (m *Monitor) begin() *counters {
	c := m.shard(int(m.next.Add(1) % uint32(len(m.extra)+1)))
	c.active.Add(1)
	return c
}

func (m *Monitor) finish(c *counters, start time.Time, code int, n int64, id string, aborted bool, failure any) {
	if failure != nil {
		code = 500
	}
	elapsed := time.Since(start)
	c.record(code, n, elapsed, failure != nil, aborted)
	if m.logger != nil && (m.access || code >= 500 || aborted) {
		level := slog.LevelInfo
		if code >= 500 || aborted {
			level = slog.LevelError
		}
		m.logger.Log(context.Background(), level, "JetHTTP request", "request_id", id, "status", code, "bytes", n, "elapsed", elapsed)
	}
	if failure != nil {
		panic(failure)
	}
}

// Middleware measures completed application actions, before socket delivery.
func (m *Monitor) Middleware(next jethttp.Action) jethttp.Action {
	return func(ctx context.Context, in jethttp.Input) (out jethttp.Reply) {
		c, start := m.begin(), time.Now()
		defer func() { m.finish(c, start, out.Status, int64(len(out.Body)), in.ID, ctx.Err() != nil, recover()) }()
		return next(ctx, in)
	}
}

// Measure tracks website handlers including streamed responses.
func (m *Monitor) Measure(next web.Handler) web.Handler {
	return func(w *web.Response, r *web.Request) {
		c, start := m.begin(), time.Now()
		defer func() { m.finish(c, start, w.Code, w.BytesWritten(), r.ID, w.Failed(), recover()) }()
		next(w, r)
	}
}
