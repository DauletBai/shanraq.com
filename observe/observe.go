// Package observe provides optional request logging, metrics and health probes
// for net/http. Each monitor owns its counters and has no background workers.
package observe

import (
	"context"
	"log/slog"
	prng "math/rand/v2"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"shanraq.com/internal/respond"
	"shanraq.com/internal/webpolicy"
)

// Options configures request logging. Server errors are always logged.
type Options struct {
	Logger    *slog.Logger
	AccessLog bool
}

// Monitor is shared by all handlers whose metrics should be aggregated.
type Monitor struct {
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

type requestKey struct{}

// Keep the immutable metadata and its context in one allocation. Parent
// deadlines, cancellation and unrelated keys must remain visible.
type requestInfo struct {
	context.Context
	id     string
	logger *slog.Logger
}

func (info *requestInfo) Value(key any) any {
	if _, ok := key.(requestKey); ok {
		return info
	}
	return info.Context.Value(key)
}

// RequestID returns the server-generated identifier or an empty string.
func RequestID(ctx context.Context) string {
	info, _ := ctx.Value(requestKey{}).(*requestInfo)
	if info == nil {
		return ""
	}
	return info.id
}

// Logger returns the monitor's logger with the request ID attached.
// Outside HTTP middleware it returns the default logger.
func Logger(ctx context.Context) *slog.Logger {
	info, _ := ctx.Value(requestKey{}).(*requestInfo)
	if info == nil {
		return slog.Default()
	}
	return info.logger.With("request_id", info.id)
}

// HTTP assigns a fresh ID, records metrics, logs failures and recovers panics.
// Wrap the mux so that request logs include its matched pattern.
func (m *Monitor) HTTP(next http.Handler) http.Handler { return m.wrap(next, true) }

// Measure records the same metrics and protects against panics without adding
// request IDs or successful access logs.
func (m *Monitor) Measure(next http.Handler) http.Handler { return m.wrap(next, false) }

// requestMeta keeps mutable header slots separate from the logged ID.
type requestMeta struct {
	info   requestInfo
	header [1]string
	fields respond.Fields
}

// initRequest installs the initial context before any handler sees r.
func initRequest(r *http.Request, ctx context.Context) {
	*r = *r.WithContext(ctx)
}

func (m *Monitor) wrap(next http.Handler, full bool) http.Handler {
	policy, _ := next.(webpolicy.Handler)
	return webpolicy.Monitored(func(w http.ResponseWriter, r *http.Request, initial context.Context) {
		started := time.Now()
		rec := responsePool.Get().(*response)
		rec.ResponseWriter = w
		defer rec.release()
		var id string
		var defaults *webpolicy.Fields
		if full {
			id = requestID()
			// Allocate policy fields with the metadata only for an adjacent
			// policy. Never pool storage referenced by a context or header.
			var meta *requestMeta
			if policy != nil {
				bundle := new(struct {
					requestMeta
					defaults webpolicy.Fields
				})
				meta, defaults = &bundle.requestMeta, &bundle.defaults
			} else {
				meta = new(requestMeta)
			}
			parent := initial
			if parent == nil {
				parent = r.Context()
			}
			meta.info = requestInfo{Context: parent, id: id, logger: m.logger}
			meta.header[0] = id
			w.Header()["X-Request-Id"] = meta.header[:]
			rec.meta = meta
			rec.http11 = r.ProtoMajor == 1 && r.ProtoMinor == 1 && r.Method != http.MethodConnect
			if initial == nil {
				r = r.WithContext(&meta.info)
			} else {
				initial = &meta.info
			}
		}
		if initial != nil {
			initRequest(r, initial)
		}
		// Keep both updates of the in-flight gauge on the same shard.
		c := &m.counters
		if len(m.extra) > 0 {
			c = m.shard(prng.IntN(len(m.extra) + 1))
		}
		c.active.Add(1)
		defer func() {
			failure := recover()
			abort := failure == http.ErrAbortHandler
			crashed := failure != nil && !abort
			if crashed {
				if rec.status == 0 && !rec.hijacked {
					clear(w.Header())
					webpolicy.Apply(w.Header())
					if id != "" {
						w.Header()["X-Request-Id"] = []string{id}
					}
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Cache-Control", "no-store")
					rec.WriteHeader(http.StatusInternalServerError)
					_, _ = rec.Write([]byte(`{"error":"internal_error"}`))
				} else {
					abort = true
				}
			}
			status := rec.status
			if status == 0 && !abort && !rec.hijacked {
				status = 200
			}
			elapsed := time.Since(started)
			c.record(status, rec.bytes, elapsed, crashed, abort)
			if crashed || status >= 500 || full && m.access {
				level := slog.LevelInfo
				if crashed || status >= 500 {
					level = slog.LevelError
				}
				if m.logger.Enabled(r.Context(), level) {
					var location slog.Attr
					if crashed {
						// Log a source location without dumping panic values or arguments.
						if _, file, line, ok := runtime.Caller(2); ok {
							location = slog.String("panic_at", filepath.Base(file)+":"+strconv.Itoa(line))
						}
					}
					m.logger.LogAttrs(r.Context(), level, "HTTP request",
						slog.String("request_id", id), slog.String("method", r.Method),
						slog.String("route", r.Pattern), slog.Int("status", status),
						slog.Int64("bytes", rec.bytes), slog.Duration("duration", elapsed),
						slog.Bool("panic", crashed), slog.Bool("aborted", abort), location)
				}
			}
			// A partial response must never look like a successful complete body.
			if abort {
				panic(http.ErrAbortHandler)
			}
		}()
		if defaults != nil {
			policy(rec.writer(), r, defaults)
			return
		}
		next.ServeHTTP(rec.writer(), r)
	})
}
