# JetHTTP checks

Run `make perf-ci` for allocation limits and action benchmarks. Exercise
all current adapters in Docker with `make check-jethttp-crud` and
`make check-jethttp-postgres`. These short checks validate responses.
Use `make perf-jethttp-inmemory` and `make perf-jethttp-crud64` for measurements.
Keep smoke runs and failed runs out of the rankings. Compare only equivalent
workloads and report CPU, memory, errors and latency alongside throughput.

The [published baseline](benchmarks/README.md) has a separate row set.
The external adapters compile in a disposable benchmark module.

## WebSocket checks

Run `go test -race ./jethttp/ws` for correctness. Run
`go test -run '^$' -bench '^(BenchmarkPeerEcho|BenchmarkPeerInline|BenchmarkBroadcast)$' -benchmem ./jethttp/ws`
separately to measure message processing. Compare the same payload,
subscriber count and callback model. A queued broadcast can still lose
a subscriber before delivery. Keep these results separate from CRUD
throughput. See the [WebSocket guide](websocket.md) for queue behavior.

## Native layouts and notifications

Run `go test -run '^$' -bench '^(BenchmarkBookLayout|BenchmarkNotification|BenchmarkCatalogLayout)$' -benchmem ./view ./mail`.
The layout uses a typed loader, nested partials and an anchor. The catalog
compares 0, 24 and 128 rows separately, each with a featured book, a shared
component and an availability condition. The notification
includes both plain and HTML rendering plus validation. Each comparison checks
identical output with owned response bodies. These are in-process measurements
without TCP, SMTP or database access. Keep the two workloads separate.

For caller-supplied storage, run
`go test -run '^$' -bench '^BenchmarkCatalogReply$' -benchmem ./view`.
Both cases verify the full output. Reuse provides the exact capacity needed,
including for the 128-row page. The connection buffer remains limited to 4 KiB.

For the actual native handler, run
`go test -run '^$' -bench '^BenchmarkNativeCatalogTCP$' -benchmem -benchtime=32768x ./view`.
Eight loopback clients check every page and reconnect after 1,000 requests.
The 24-row page fits the connection buffer. The 128-row and 480-row pages
exercise the 16 KiB and 64 KiB shared buffers respectively. Run
`go test -run '^$' -bench '^BenchmarkNativeCatalogBurstTCP$' -benchmem -benchtime=131072x ./view`
for 128 rows with 64 clients. Report each size and client count separately.
The overall p50, p99 and p99.9 include all requests. At 131,072 requests,
each client opens three sockets. The 192 first requests alone outnumber the
slowest 0.1% of requests. Check `opens` and `open-p99-us` (first request
including the dial) alongside `reuse-p999-us` (subsequent requests on the
same socket). The benchmark separates these samples after timing. Compare
repeated runs with the same CPU affinity or quota and request count.

The loopback client and server share a process. Bytes allocated per operation measure
allocation traffic and do not describe the resident memory of the server.
For memory comparisons, run the load generator separately. Sample the
server's `/memory/classes/heap/stacks:bytes` and
`/memory/classes/heap/objects:bytes` with Go's `runtime/metrics` in a
separate diagnostic run. Record the sampling interval and the process
peak RSS. A zero-allocation render can still grow a goroutine stack or
use a [shared workspace](template-engines.md). Run the timing comparison
again with sampling disabled.

Use `go test -run '^$' -bench '^BenchmarkStaticHTML$' -benchmem ./jethttp/web`
to compare buffered and direct delivery of a fixed public document.
This includes framing and excludes socket I/O.

## Comparing two local builds

Set `JETHTTP_BASELINE_DIR` to a separate trusted checkout of the framework
before running the two measurement targets. With this option the runner
uses the same application, client and pinned dependencies for both builds.
It measures JetHTTP with batching disabled in eight alternating pairs at
8 and 128 connections. The PostgreSQL target uses a fixed pool of 64.
Each round includes separate GET8 measurements outside the five-method
CRUD score. The runner checks SQL counts before accepting a database run.
Unset the variable to resume the full cross-framework comparison.

Run `go test -run '^$' -bench 'Website.*TCP' -benchtime=65536x ./jethttp/web`
for a separate eight-client HTML loopback check. Its latency includes
the local client, connection setup and reconnects. It does not measure
database work or the public internet.

For a typed page comparison, run `go test -run '^$' -bench '^BenchmarkClock$' -benchmem ./examples/reactive`
and `go test -run '^$' -bench '^BenchmarkClockTCP$' -benchtime=262144x ./examples/reactive`.
Both variants render the same text fields on each request. The client verifies
status, length and bytes. This measures server rendering with scripts off.
Measure DOM updates separately in a browser.

To isolate buffer reuse on the generated catalog, run
`go test -run '^$' -bench '^BenchmarkCatalog$' -benchmem ./examples/reactive`
and `go test -run '^$' -bench '^BenchmarkCatalogTCP$' -benchtime=131072x -benchmem ./examples/reactive`.
`Owned` returns an independent body. `Reuse` supplies a preallocated buffer
for rendering or borrows one per connection for TCP. Both check every body.
The TCP allocation count includes the client. Keep this comparison separate
from comparisons between renderers that own their output.

Append `-args -catalog-clients=128` to the TCP command to select 128
clients (default 8, range 1–256). Compare builds with the same client
harness. Workers start together and timing includes the first connection
and reconnections every 1,000 requests per worker. For example, a run with
65,536 requests and 256 clients stops before the first reconnect. Compare
percentiles at a fixed client count and request budget.

Use `go test -run '^$' -bench '^BenchmarkCatalogText$' -benchmem ./examples/reactive`
for a separate rendering check with plain and live markup. Only the product
name varies between ASCII, Kazakh, Russian and HTML-sensitive text. Each
case reuses a buffer large enough for its entire output. This excludes
browser updates and TCP.

Run `scripts/perf/templates/run.sh` to compare `html/template`, `shanraq.com/jettmpl`,
`templ` and `quicktemplate` on the same 24-item catalog. Use Go 1.27.5 and
Docker with at least four CPUs. The script installs pinned generators in a
temporary module, cross-compiles a Linux test binary and runs it without
external network access. Shanraq itself needs no additional modules.

Each renderer owns its output with the same initial capacity hint. Setup
checks every renderer against the standard HTML byte for byte. Eight balanced
rounds rotate renderer order and the order of 8, 64, 128 and 256 TCP clients.
Each renderer handles 65,536 checked GETs per client count per round.
The separate render-only test runs once per renderer per round. Report the
median of each round metric separately. The cgroup CPU counters include
startup, calibration, the client, the server and sorting. The memory peak
applies to the container across all runs.
These results exclude database access, browser scripts, TLS and external
network latency. They describe this page and these inputs only.
