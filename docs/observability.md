# Observability

Run `go run ./examples/observe` and open [localhost:8085](http://localhost:8085/).
The [sample API](../examples/observe/) has a fast route, a slow route, a
missing route and a simulated panic. Match a response ID to the JSON event
in the terminal. Pause the simulated dependency to compare liveness and
readiness. The dashboard and probes run outside the monitored API, so they
do not inflate its counters.

## Monitor an application

Use one monitor per group of handlers. The following setup assumes a public
mux, a protected administration mux and an application database.

```go
func instrument(public, admin *http.ServeMux, db *sql.DB) http.Handler {
    m := observe.New(observe.Options{
        Logger:    slog.New(slog.NewJSONHandler(os.Stdout, nil)),
        AccessLog: true,
    })
    public.HandleFunc("GET /healthz", observe.Health)
    public.HandleFunc("GET /readyz", observe.Ready(time.Second, db.PingContext))
    admin.HandleFunc("GET /metrics", m.Metrics)
    admin.HandleFunc("GET /metrics/db", observe.PoolMetrics(db))
    return m.HTTP(public)
}
```

Serve the administration mux on a restricted listener. Do not publish it
through the public reverse proxy. Put monitoring outside the application
mux to capture the matched route and count cache hits, denials and handler
failures. Place probes on a separate mux to exclude them from totals.

New `shnrq` applications already wrap the mux and register both probes.
Add dependencies to `observe.ReadyUntil(ctx, time.Second, db.PingContext)`
to preserve [shutdown readiness](production.md). The generated
app leaves the metrics endpoint unregistered. Register it explicitly
on your administration server. Set `HTTP_ACCESS_LOG=1` to enable access
logs for all requests. Server failures are logged in either mode.

## Choose the cost per request

- `m.Measure(next)` records counters, duration and panic recovery. Successful
  requests need no ID or access log.
- `m.HTTP(next)` adds a new server-generated `X-Request-ID` to the response
  and request context. It replaces any client-supplied ID for correlation.
  Incoming headers remain available to application code.
- `AccessLog: true` enables a completion event for every request in HTTP
  mode. Choose an appropriate slog level and destination. Log writes are
  synchronous. See [benchmark results](performance.md) for measured costs.

Use `observe.RequestID(r.Context())` for a support reference. Application
events can share the same identifier.

```go
observe.Logger(r.Context()).InfoContext(r.Context(), "report generated",
    "rows", len(rows))
```

The default logger is `slog.Default()`. Completion events include the method,
mux pattern, final status, bytes written, duration and panic or abort flags.
The standard JSON handler writes durations in nanoseconds. The middleware
does not log query strings, bodies, credentials or raw panic values.
`shanraq.WriteError` also emits the internal error for unexpected failures
with the same request ID. Keep sensitive values out of application errors
and custom log fields. Count HTTP failures using the status counters to
avoid counting two log records for one request.

A panic in the handler goroutine before a final response produces a generic
JSON 500. The server event includes a source location when available.
After a response has started the middleware aborts the stream using
`http.ErrAbortHandler`. It preserves an intentional abort without counting
it as a panic. The recorded status reflects the already committed response.
Use `http.NewResponseController` for streaming and connection control.
A hijacked connection is measured up to the handler's return only.

## Health and readiness

`observe.Health` returns 200 independently of external services.
`observe.Ready(timeout, checks...)` runs checks sequentially under a single
deadline. It returns 503 on failure, timeout or panic without exposing the
dependency error. With zero checks it behaves like the liveness probe.
Concurrent probes share one in-progress attempt. Use context-aware checks.
An uncooperative check keeps readiness false until it exits and prevents
additional check goroutines from accumulating.

## Metrics

`observe.PoolMetrics(db)` reads a single `db.Stats()` snapshot without
checking out a connection. It reports open, in-use, idle and maximum
connections, cumulative waits and wait seconds, and closures by reason.
Scrape each [pool](postgres.md#configure-one-pool) at a separate protected
path. No DSN, query text or parameter values appear in the output.

`m.Metrics` serves the [Prometheus text format](https://prometheus.io/docs/instrumenting/exposition_formats/)
version 0.0.4. Scrape each replica separately. Counters reset on restart.
`m.Snapshot()` reads the same process-local counters for diagnostics.
Each monitor uses one set of counters per Go execution slot at construction
(up to 32 sets). Each request updates a single set. Snapshot and scrape
costs scale with the number of sets. See the [concurrency measurements](performance.md#concurrency-and-scalability).

| Metric | Meaning |
| --- | --- |
| `shanraq_http_requests_total{class}` | Finished requests by status class, with `unknown` for no final HTTP status |
| `shanraq_http_in_flight` | Active handler calls |
| `shanraq_http_response_bytes_total` | Body bytes accepted by the writer before transport framing |
| `shanraq_http_panics_total` | Recovered handler panics |
| `shanraq_http_aborted_total` | Deliberate aborts and interrupted partial responses |
| `shanraq_http_request_duration_seconds` | Handler latency histogram with 12 finite bounds and a final +Inf bucket |

Only fixed status classes and histogram bounds create series. URLs, IDs
and account names never become labels. Concurrent updates can occur between
counter reads. Histograms record one bin per request and compute cumulative
counts when scraped. The measured duration excludes completion log output.

For the five-minute p95 across replicas, use this PromQL expression.

```promql
histogram_quantile(0.95, sum by (le) (rate(shanraq_http_request_duration_seconds_bucket[5m])))
```

## Aggregate site statistics

The documentation site optionally exports a private JSON file when
`SITE_STATS_DIR` points to an absolute directory owned by its service
account with mode 0700. Keep this directory outside every web root.
Leave the variable unset to disable collection. The exporter replaces
`traffic.json` with a mode 0600 file every 30 seconds and on shutdown.
No dashboard, metrics endpoint or visitor cookie is added to the public site.

The site retains up to 168 UTC hour buckets across restarts. Counts cover
GET requests to a fixed set of pages and three demo redirects. They include
repeat visits and automated requests. A redirect does not confirm a demo
login. Elapsed times cover application page handling, with upper bounds
of 1, 2, 4, 8, 16, 32, 64 and 128 ms plus an overflow bucket. HTTP status
totals cover all requests since the current process started. Waitlist counts
cover active registrations grouped by platform and intended use, with no
addresses or receipt hashes. The report excludes URLs outside the allowlist,
query values, referrers, client IPs and request bodies.
