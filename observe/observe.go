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
	"sync/atomic"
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

// Keep the immutable metadata together with its context. Parent
// deadlines, cancellation and unrelated keys must remain visible.
type requestInfo struct {
	context.Context
	identity webpolicy.Identity
}

func (info *requestInfo) Value(key any) any {
	if _, ok := key.(webpolicy.IdentityKey); ok {
		return &info.identity
	}
	return info.Context.Value(key)
}

// RequestID returns the server-generated identifier or an empty string.
func RequestID(ctx context.Context) string {
	info, _ := ctx.Value(webpolicy.IdentityKey{}).(*webpolicy.Identity)
	if info == nil {
		return ""
	}
	return info.ID
}

// Logger returns the monitor's logger with the request ID attached.
// Outside HTTP middleware it returns the default logger.
func Logger(ctx context.Context) *slog.Logger {
	info, _ := ctx.Value(webpolicy.IdentityKey{}).(*webpolicy.Identity)
	if info == nil {
		return slog.Default()
	}
	return info.Logger.With("request_id", info.ID)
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

// A native stream processes one request at a time. The recorder and
// metrics slot belong to that stream. Escaping contexts live separately
// in small, single-use groups. No slot is ever refilled or references
// the recorder, stream or request.
type nativeStream struct {
	owner *Monitor
	rec   response
	count *counters
}

func (m *Monitor) stream(initial *webpolicy.TransportRequest) *nativeStream {
	s, _ := initial.Stream.(*nativeStream)
	if s == nil || s.owner != m {
		slot := int((m.next.Add(1) - 1) % uint32(len(m.extra)+1))
		s = &nativeStream{owner: m, count: m.shard(slot)}
		initial.Stream = s
	}
	return s
}

func (m *Monitor) wrap(next http.Handler, full bool) http.Handler {
	policy, _ := next.(webpolicy.Handler)
	return webpolicy.Monitored(func(w http.ResponseWriter, r *http.Request, initial *webpolicy.TransportRequest) {
		started := time.Now()
		var stream *nativeStream
		var rec *response
		if full && policy != nil && initial != nil && initial.Match.Route != nil {
			stream = m.stream(initial)
			rec = &stream.rec
			defer rec.reset()
		} else {
			rec = responsePool.Get().(*response)
			defer rec.release()
		}
		rec.ResponseWriter = w
		var id string
		var defaults *webpolicy.Fields
		var lookupPattern string
		ctx := r.Context()
		if initial != nil {
			ctx = initial.Context
		}
		if full && policy != nil && initial != nil && initial.Headers != nil {
			// Only the exact native writer can defer the mutable map. Keep the
			// escaping context independent of all connection-owned storage.
			id = rec.nextID()
			identity := webpolicy.Identity{ID: id, Logger: m.logger}
			if initial.Identity != nil {
				*initial.Identity = identity
			} else {
				ctx = &requestInfo{Context: ctx, identity: identity}
			}
			rec.policy = initial.Headers
			rec.policy.RequestID = id
		} else if full {
			id = rec.nextID()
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
			meta.info = requestInfo{Context: ctx, identity: webpolicy.Identity{ID: id, Logger: m.logger}}
			ctx = &meta.info
			meta.header[0] = id
			w.Header()["X-Request-Id"] = meta.header[:]
			rec.meta = meta
			rec.http11 = r.ProtoMajor == 1 && r.ProtoMinor == 1 && r.Method != http.MethodConnect
		}
		// Keep both updates of the in-flight gauge on the same shard.
		c := &m.counters
		if stream != nil {
			c = stream.count
		} else if len(m.extra) > 0 {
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
				pattern := lookupPattern
				if pattern == "" {
					pattern = r.Pattern
				}
				if m.logger.Enabled(ctx, level) {
					var location slog.Attr
					if crashed {
						// Log a source location without dumping panic values or arguments.
						if _, file, line, ok := runtime.Caller(2); ok {
							location = slog.String("panic_at", filepath.Base(file)+":"+strconv.Itoa(line))
						}
					}
					m.logger.LogAttrs(ctx, level, "HTTP request",
						slog.String("request_id", id), slog.String("method", r.Method),
						slog.String("route", pattern), slog.Int("status", status),
						slog.Int64("bytes", rec.bytes), slog.Duration("duration", elapsed),
						slog.Bool("panic", crashed), slog.Bool("aborted", abort), location)
				}
			}
			// A partial response must never look like a successful complete body.
			if abort {
				panic(http.ErrAbortHandler)
			}
		}()
		writer := rec.writer()
		handler := next
		if full && policy != nil {
			handler = policy(writer, r, defaults)
			if handler == nil {
				return
			}
			// Both transports have now passed the same policy. A typed
			// lookup only needs the context, regardless of who owns r.
			if mux, ok := handler.(respond.LookupMux); ok {
				var match respond.LookupMatch
				if initial != nil && initial.Match.Mux == mux.ServeMux {
					match = initial.Match
				} else {
					match = mux.Match(r)
				}
				if match.Route != nil {
					lookupPattern = match.Route.Pattern
					match.Route.SendContext(writer, r, ctx, match.Value)
					// Only the context and immutable value escape. SendContext
					// clones the request before calling any error handler.
					if initial != nil {
						initial.Reusable = true
					}
					return
				}
				handler = mux.ServeMux
			}
		}
		if initial != nil {
			initRequest(r, ctx)
		} else if full {
			r = r.WithContext(ctx)
		}
		handler.ServeHTTP(writer, r)
	})
}
