# Observability

For JetHTTP, wrap an action with `jethttp.Middleware` and correlate
events using `jethttp.RequestID(ctx)`. Keep tokens and request bodies out of
logs. See [request data](jethttp.md#access-control-and-request-data).
The example below uses the standard HTTP monitor.

Run `go run ./examples/observe` and open [localhost:8085](http://localhost:8085/).
The [sample API](../examples/observe/) has a fast route, a slow route, a
missing route and a simulated panic. Match a response ID to the JSON event
in the terminal. Pause the simulated dependency to compare liveness and
readiness. The dashboard and probes run outside the monitored API, so they
do not inflate its counters.

## Cluster reports

Use the same probes that decide whether an application can receive traffic.
In a trusted private directory outside the document root, reserve a separate
file for each producer. The following flags extend the
[supervisor and gateway examples](cli.md). Put them before the executable
or list of origins.

| Producer | Optional flag |
| --- | --- |
| `shnrq supervise` | `-cluster-file /var/lib/myapp/metrics/replicas.json` |
| `shnrq failover` | `-cluster-file /var/lib/myapp/metrics/gateway.json` |

For a [PostgreSQL cluster](postgres.md#primary-discovery), register
`cluster.Check` with readiness. In the long-running server function, add

```go
stop, err := observe.StartClusterExport("/var/lib/myapp/metrics/postgres.json", cluster.Snapshot)
if err != nil {
    return err
}
defer stop()
```

Create the parent directory first. Choose a new path or an existing
report of the same kind. The exporter replaces its file on
startup and every five seconds using a temporary file (0600 on Unix).
The initial write must succeed. Later errors are logged. A graceful stop
publishes `Stopped: true`. A crash can leave an old file. Check the UTC
`Updated` and per-node `Checked` timestamps even if the file was just
copied. A zero timestamp means no observation yet. Use a private,
read-only collection path and synchronized clocks across machines.

Each version 1 report describes one process. Match nodes by configuration
order, starting at 1 in events. `ProbeUS` holds up to 30 durations in
microseconds, oldest first. Application samples time the health and
readiness check sequence. Database samples time the role query including
pool wait. These durations do not measure user requests. `Events` holds
the latest 32 transitions. A successful first check can still leave a
node checking until it qualifies for admission.

PostgreSQL reports include pool usage and cumulative waits. Read-only
status alone cannot establish replication health. `PrimaryChanges`
counts changes between uniquely writable pools after the first selection.
`Unconfirmed` counts failed commit calls with potentially unknown outcomes.
Reconcile the operation before retrying it. Each application process sees
its own pools and transactions. Reports reset at restart.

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
  Incoming headers remain available to application code. The monitor
  encodes 32 IDs at a time. Each ID uses a distinct 26-character slice
  of an immutable string. Keeping one ID can retain 832 bytes. See the
  [monitored transport measurements](benchmarks/production-transport.md).
  Treat IDs as log references only. Never use one to grant
  access or to authenticate a caller.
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

The monitor forwards `io.WriteString` to writers that support it and
falls back to `Write` for other writers. It records the byte count
returned by the writer, including partial writes. A HEAD handler can
therefore report a positive byte count even though the response has
no body on the wire.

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

## Scheduler delays

Use `observe.SchedulerProbe` to sample scheduler pressure in a running
application. Call it from an existing periodic diagnostic task.

```go
var probe observe.SchedulerProbe
probe.Sample() // Establish the baseline.
for range ticker.C {
    s := probe.Sample()
    if s.Samples > 0 {
        slog.Info("scheduler waits", "samples", s.Samples,
            "at_least_1ms", s.AtLeast1ms, "p99_floor_us", s.P99FloorUS)
    }
}
```

Each probe reads Go's cumulative `/sched/latencies:seconds` histogram
and subtracts the previous counts. It has no background worker and
does not change the HTTP middleware. Concurrent calls serialize and
advance a shared baseline. Use a separate probe for each consumer.

The runtime samples waits between becoming runnable and actually running
across the entire process. These samples do not measure time blocked
on a socket or identify a particular handler. `P99FloorUS` and
`P999FloorUS` give the lower edges of the containing histogram buckets
in microseconds. `AtLeast1ms` counts only buckets starting at 1 ms or
higher. A bucket spanning that threshold is excluded. Compare the
fraction of long waits with the application's own request latency,
CPU use and missed deadlines. See the [paired test](performance.md#stage-xv-runtime-scheduling-and-latency-reduction).

## Aggregate site statistics

The documentation site optionally exports a private JSON file when
`SITE_STATS_DIR` points to an absolute directory owned by its service
account with mode 0700. Keep this directory outside every web root.
Leave the variable unset to disable collection. The exporter replaces
`traffic.json` with a mode 0600 file every 30 seconds and on shutdown.
The site serves no public report. Version 2 starts a new series because
version 1 counted raw GETs. Keep an operator copy of v1 before migrating.

- Open [Traffic preferences](https://shanraq.com/privacy#exclude) once in
  each working browser profile. The exclusion is a first-party, HttpOnly,
  host-only Secure cookie valid for one year. Removing it on the preferences
  page resumes counting. DNT and GPC still take precedence.
- Views require a visible documentation or product page and a same-origin
  browser event. Prefetches, common bots, module discovery and requests
  from excluded browsers are filtered. Demo redirects are separate and
  do not confirm a login. The standalone catalog has no tracking script.
- A seven-day HttpOnly cookie selects a random position among 32,768 bits.
  The site stores only the union per UTC hour. Linear counting over the
  last 24 or 168 buckets estimates distinct browsers. No IP address, raw
  identifier, query, referrer or registration goes into these buckets.
  Blocked cookies, multiple devices, automation and disabled JavaScript
  affect the estimate. A saturated bitmap returns -1 (unavailable).
- Daily totals follow Kazakhstan time (UTC+05:00) and expire after 366
  calendar days. They contain no browser bitmaps. A browser active on
  two days contributes two visitor-days. Missing dates have no samples.
  Page views have separate counts by browser family, OS, device category
  and approximate country. Counts before this change remain unclassified.
- Set `SITE_COUNTRY_DB` to a local gzip-compressed [DB-IP Country Lite CSV](https://db-ip.com/db/download/ip-to-country-lite).
  Download a fresh file monthly, check the published checksum of the
  decompressed CSV, run the site configuration check and restart. Without
  this file countries are unknown. The site consults only the local data,
  trusts the last forwarded address only behind the loopback production
  proxy, and attributes [IP Geolocation by DB-IP](https://db-ip.com/)
  under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
- HTTP status totals cover all requests since process start for diagnostics.
  Handler latency covers eligible page requests in buckets up to 1, 2, 4,
  8, 16, 32, 64 and 128 ms plus overflow. Waitlist totals count active
  registrations by platform and use independently of analytics preferences.
- These features are specific to the official HTTPS origin shanraq.com.
  Applications built with the framework never enable them automatically.

### Offline kits

To enable first-party downloads on the official site, put the six ZIPs from
[the candidate release](https://github.com/DauletBai/shanraq.com/releases/tag/v0.1.0-rc.2)
in a directory that the service can read but cannot modify. Set SITE_KIT_DIR
to its absolute path alongside SITE_STATS_DIR. Run the site with -check
before restarting. It verifies each archive against the SHA-256 digest in
cmd/site/kits.go. Review the release, filenames and hashes together on upgrades.

An eligible transfer counts once after the server sends the whole ZIP
and receives a single-use receipt from the browser after SHA-256 verification.
Receipts expire after ten minutes and the pending table is bounded. A restart
or lost acknowledgement can undercount. This measures delivery to a browser.
It cannot establish a disk save, installation, purchase or unique customer.
Direct GitHub downloads and Go proxy fetches are outside these counts.
No paid product is served here. A future authorized Studio delivery must
select the paid edition on the server and use the same receipt protocol.
