# Performance engineering

Measure the smallest realistic operation before changing a hot path. Check
correctness, time and allocations together. Inspect distributions across
multiple runs before attributing changes to a specific optimization.

## Docker cross-framework benchmarks

Use `make perf-docker-check` to verify the ten monitored adapters without
timing. Run `make perf-docker` on an idle host for four tables of medians.
The runner needs a local Linux Docker engine on arm64 or amd64 with cgroup
v2 and enough CPU for a two-core server and a four-core client. It builds
one static Linux binary in a temporary Go module, imports it directly
and uses an internal Docker network without publishing host ports.
Each process has a 512 MiB limit. Images, networks, containers and temporary
reports created for the run are removed on exit.

The comparison covers Shanraq readhttp (explicit public mode), Shanraq
net/http, Go net/http with ServeMux, Fiber, raw fasthttp, Echo, Gin,
Chi, Goravel with Gin and Laravel Go. The framework adapters share the
monitored profile from the loopback suite. The fasthttp baseline matches
the two routes by hand and uses the same fasthttp version as Fiber.
Each adapter encodes JSON per request with its own implementation.
These numbers include routing, encoding, monitoring and I/O.

* Before timing, probe two different IDs, the list of 20 items, mixed-case
  Host and a rejected host. Verify status, exact body, framing, request
  IDs, security headers and monitor totals. Any fallback to net/http on
  the readhttp server fails the run.
* Use 8 and 128 persistent HTTP/1.1 connections, one outstanding GET
  per socket. Measure `/items/42` (json) and `/items` (list) separately.
  Warm up with 8,192 requests per scenario, then time 131,072.
  Validate every response. Transport failures or mismatches stop the run.
* Start each server in a fresh container per round. Reverse the adapter
  order in rounds two and four and shift the second pair by five places.
  Rotate scenario order so each visits all four positions. The report
  requires all 160 measurements and uses the middle two values for each
  median. Latency columns show medians of per-round nearest-rank client
  percentiles, including validation time. p99.9 is the observation at
  rank `ceil(0.999 × requests)` in the sorted sample. Short runs have few
  observations in this tail, so inspect individual rounds as well.
* CPU is process user plus system time over elapsed wall time, with
  100% per core. CPU µs/req divides each round's server CPU time by
  completed requests before computing medians. Server CPU uses two
  out-of-band snapshots bracketing the interval. The report checks that
  CPU percent agrees with req/s × CPU µs/req divided by 10,000 within
  CSV rounding. RSS is resident process memory sampled after timing,
  including common dependencies. It is neither peak memory nor allocations
  per request. Inspect client CPU too. Near 400% the driver can limit
  measured throughput.

Use `make perf-docker-latency` for a separate sweep of all ten adapters.
It doubles the number of persistent connections from 1 through 512.
Each of the four rounds measures both routes at every level, warming
8,192 requests and timing 32,768 per case. The sweep reverses direction
in even rounds and swaps route order for rounds three and four.
The report requires 800 measurements. Use `--latency` on both the
runner and reporter for raw CSV. Keep the two sample sizes separate.

On Linux the public native listener can yield to other runnable goroutines
after sending a fast keep-alive response. This applies when at least three
native sockets per Go scheduler processor are open, with fewer than 16 in
total and more than one processor at startup. The count includes idle sockets.
Buffered follow-up requests and exchanges taking 250 µs or longer skip it.
The loop checks an 8 µs budget after each yield, up to 32 times. This is
a scheduling hint, not a hard time limit. It can trade CPU time for lower
median latency. Check p99 and server CPU time per request as well as req/s.
Neither the process scheduler width nor the HTTP policy changes.

For a manual audit, pipe `bash scripts/perf/frameworks.sh --docker` into
`go run ./scripts/perf/dockerreport` or capture the CSV on stdout.
Revision, compiler, executable checksum, adapter progress and macOS power
source go to stderr. A dirty revision includes local edits. Keep Docker
Desktop results separate from runs on independent hosts and from the
smaller two-transport check below.

### Profile the readhttp server in Docker

Run `make perf-docker-profile` for eight connections or
`make perf-docker-profile BENCH_CONNECTIONS=128` for the high-concurrency
control. Both use the same monitored server, client validation and container
limits as the comparison. The server records its CPU profile during preflight
and four passes (single item, list, list, single item), each with 8,192
warmup requests and 262,144 timed requests. The profile travels over a
dedicated connection on the existing internal control port. No HTTP profiling
route is installed. The command discards instrumented rates, prints the top
functions and saves a unique profile in `bin/perf`. Inspect cumulative costs
with `go tool pprof -top -cum <profile>`. Parent and child costs overlap.
Always measure performance in separate runs with profiling disabled.

## Two-container HTTP check

Run `scripts/perf/public-http.sh` from the repository root on an idle
machine with a local Linux Docker engine. It imports a single statically
linked binary, uses a temporary internal network and publishes no ports.
The server and client each get a limit of two CPUs and 256 MiB. They
share hardware and, on Docker Desktop, a Linux VM. This is a local
transport comparison, not an independent multi-host benchmark.

The same binary, marked route, host policy and monitor run in both modes.
`stdlib` selects `HTTP_NATIVE=0`. `native` selects `HTTP_PUBLIC_NATIVE=1`.
Each response includes a six-byte marker so a fallback invalidates the
native run. Every request checks the status, body, security header and
request ID. Four rounds per mode run in ABBA then BAAB order. Each
uses 8 then 128 persistent connections, one outstanding GET per socket,
16,384 warm-up and 524,288 timed requests per concurrency level.
CSV shows end-to-end throughput and nearest-rank p50 and p99 in ms,
including client validation. Compare medians across all rounds at each
concurrency. Client CPU and VM scheduling may limit both measurements.

## Measuring the readhttp lookup path

Run these checks separately on an idle machine. Use the same Go version,
processor count, workload and test code for both builds.

```sh
GOMAXPROCS=4 go test ./readhttp -run '^$' -bench '^Benchmark(Scan|NativeLookupLifecycle|NativeConcurrent|NativeBurst)$' -benchmem -count=8
GOMAXPROCS=4 go test ./readhttp -run '^$' -bench '^BenchmarkNativeTCP$' -benchtime=250000x -count=8
```

`Scan` measures a repeated public header block. `NativeLookupLifecycle`
and `NativeConcurrent` replay alternating item IDs through routing,
policy checks, monitoring and JSON serialization in memory. `NativeBurst`
reports time and bytes per simulated connection. Its 4- and 5-request
cases straddle the first allocation boundary. Monitored lookups reserve
four single-use contexts initially, another 28 if needed, then groups of
32. Continuing past four costs one extra allocation per connection.

`NativeTCP` doubles persistent loopback connections from 1 to 512 with one
outstanding request each. Each client warms up once before timing and
checks the status, request ID, length and alternating JSON body. A transfer
to the standard server fails this benchmark. Throughput and p50, p95, p99 and p99.9 include
client work. The client and server share the same CPU budget. For a paired
comparison, alternate which binary runs first, report the median of all
runs at each concurrency, and keep the in-memory results separate.

### HTTP/1.1 pipelining

Set `server.NativeBatchWrites = true` on a server returned by
`readhttp.NewMixed` or `readhttp.NewNative` before serving to coalesce
small replies for fast, independent lookups. The default is off. Requests
still execute sequentially per connection. Only complete, already buffered
requests can join a group of up to eight. A slow handler can delay earlier
replies. Avoid this option on routes that depend on earlier responses being
delivered first. Ordinary keep-alive alone does not create a pipeline.

```sh
GOMAXPROCS=4 go test ./readhttp -run '^$' -bench '^BenchmarkNativePipeline$' -benchtime=200000x -count=8
GOTOOLCHAIN=go1.27.5 bash scripts/perf/frameworks.sh --native-pipeline
```

The first command measures individual response latency from the start of a
16-request write. The second uses the matched monitored profile, rotating
ten configurations through every position. It measures 65,536 requests
per configuration and depth on 128 persistent connections, after one warm-up
request per socket. Each timed group contains one or 16 lookups. Here p99
covers the **whole group** through validation of its last response. Compare
medians across rounds at the same depth. Record power source and CPU limits.
On macOS, battery runs require an explicit `BENCH_ALLOW_BATTERY=1`.

These are local diagnostics. For the separate six-route Web Frameworks
Benchmark contract see the [submission candidate](../scripts/benchmarker/README.md).

## Comparing servers

Run `PERF_BASE=<commit> make perf-production-pair` to compare
[server allocations and latency with the production middleware](benchmarks/production-transport.md).
The default server and the loopback-only read backend are measured separately.
Use `PERF_BASE=<commit> make perf-lookup-pair` for the same checks on
[typed GetJSON endpoints](benchmarks/typed-lookup.md) in both builds.
Use `PERF_BASE=<commit> make perf-mixed-pair` for a
[mixed router](benchmarks/typed-lookup.md#mixed-routers). Compare the two
typed endpoints and an ordinary `GET /other/42` separately on each server.
The POST route is registered but receives no traffic.

Use the [mixed HTTP transport benchmark](#mixed-http-transport) for a local
comparison with cold connections, keep-alive and cookie-bearing requests. For
isolated standard library experiments, see the
[Go standard library drafts](../contrib/go/README.md).
The [request memory experiment](../contrib/go/README.md#request-memory)
measures allocations during parsing and live heap on idle connections separately.
The [response header comparison](../contrib/go/README.md#http1-response-header-snapshots)
keeps the Shanraq code identical and measures server allocations separately.

For public HTML and embedded assets, see [conditional responses](benchmarks/response-pipeline.md).
Run `go test -run '^$' -bench '^BenchmarkSiteHandler$' -benchmem -cpu=2 ./cmd/site`
to measure the monitored handler with and without an ETag match.

Run `make perf-cold` to separate [route setup, first response and warm throughput](benchmarks/cold-start.md).
The diagnostic adds fresh processes for connection and first-byte timing.
Use `PERF_BASE=<commit> make perf-pair` to check the end-to-end change
against a fixed reference on the same machine.

Run `make perf-extreme` to compare [p99.99, server CPU and handler timing](benchmarks/extreme-tail.md).
The local diagnostic workload reports missed starts and measures the
monitored application separately from client dispatch and verification.

Run `make perf-tail-stability` to measure [tail latency and garbage collection](benchmarks/tail-stability.md)
for a 64 KiB JSON string on the monitored default server. Inspect missed
starts and scheduled latency alongside round-trip times.

Run `make perf-network-io` to measure [HTTP/1.1 writes and latency](benchmarks/network-io.md)
for buffered responses, including 201 and 202. Use `make perf-network-trace`
to separate reads, writes and vectored writes on unwrapped TCP connections
for both transports. The optional [Go experiment](../contrib/go/README.md#http1-vectored-writes)
uses a temporary overlay.

Run `make perf-profile-http` to collect [CPU and allocation profiles](benchmarks/profile-http.md)
for a monitored JSON handler and a loopback HTTP server.

Run `make perf-unified` for [typed JSON lookups](benchmarks/unified.md)
through the default server, including cold connections, warm throughput,
p99 latency and a separate handler allocation check.

Run `make perf-adaptive` to compare the default HTTP server with and
without adaptive handler admission. The [measurements](benchmarks/adaptive.md)
include a small JSON route and a separate simulation of changing capacity.

See the [RC2 public HTML measurements](benchmarks/site-rc2.md) for
first-render costs and concurrent response times with `view.StaticHTML`.
The [follow-up measurements](benchmarks/site-assets.md) cover syntax
highlighting, static file revalidation and memory per transfer over
HTTP/1.1 and HTTP/2.

The [PublicMux measurements and Fiber source review](benchmarks/public-routes.md)
cover the experimental public JSON path, a shared in-memory replay and
cold and warm TCP results at four client counts.
The [HTTP/1.1 pipeline benchmark](benchmarks/pipeline.md) compares direct
and batched writes at 1, 32 and 128 clients. Run `make perf-pipeline`
with the standard library or `make perf-pipeline-fiber` to include Fiber
in a disposable comparison module.

## Mixed HTTP transport

Run `make perf-native-check` for untimed HTTP contract tests. Run
`make perf-native` for the checks and both measured profiles over loopback
TCP. The matched suite has nine entries in one binary. Echo, Gin, Fiber,
Chi, Goravel with Gin, Laravel Go, net/http, **shanraq net/http** and
**shanraq readhttp** each serve the same single item and the same 20-item list.
The chart ranks eight servers. Its single **Shanraq** entry shows the
readhttp result whenever both engines were measured, including archived
comparisons. Reports with only the standard server retain their net/http
label. The matched suite uses one Shanraq application running
with the default selection on a numeric loopback listener with a host
allowlist. Both `GetBoundedJSON` routes qualify. Expand the transport
check below the chart to see the same application with `StandardHTTP`
forced. Its raw key remains `Shanraq (net/http)`. The standalone
`net/http` row uses Go's router and its own application adapter. The
[route contract](production.md#mixed-http-backend) matters when comparing
these results with public listeners. The preflight checks initial dispatch
and verifies that changing the host transfers the connection to Go.

The transport comparison labels the native measurement **shanraq readhttp**
and the forced-standard measurement **shanraq net/http**. Both use the
same Shanraq code and handlers. Matched JSON retains `Shanraq` for the
native measurement. Earlier reports use `Shanraq` for the standard server
and `Shanraq-Read` for the loopback experiment. Each new connection can take the native path
at any load. A single request with a cookie can move it to Go until close.
Read the [engine walkthrough](architecture.md#how-readhttpserver-works)
before extrapolating from repeated GETs to a mixed workload.

| Entry | What accepts and serves the benchmark connections |
| --- | --- |
| shanraq readhttp | [`readhttp.NewMixed`](../readhttp/native.go) builds a `*readhttp.Server`. Its `Serve` method handles eligible reads and can transfer other traffic to `net/http`. |
| shanraq net/http | `StandardHTTP: true` forces Go's `http.Server` for every request through the same Shanraq mux. |
| net/http | A separate application uses the standard Go router and server. |
| Fiber | The [adapter](../scripts/perf/fiber.go.tmpl) calls `app.Listener`. Fiber's [`App.Server()`](https://pkg.go.dev/github.com/gofiber/fiber/v3#App.Server) returns a `*fasthttp.Server`. The benchmark uses Fiber's native stack without its [net/http adaptor](https://docs.gofiber.io/middleware/adaptor/). |

The comparison measures each complete stack for the specified workload.
Shanraq still uses Go's HTTP request parser for the first eligible header
and Go's router for every lookup. The same-app control isolates the effect
of transport selection more closely than a cross-framework comparison.

| Profile | Work on each server | Local report |
| --- | --- | --- |
| Basic | Route the GET, serialize JSON, set `nosniff` and generate a fresh request ID | `bin/perf/matched-basic.json` |
| Monitored | Also check the host allowlist, send the full six-field browser policy and record application metrics | `bin/perf/matched-monitored.json` |

Compare rows within one profile, route and worker count. The
[adapters](../scripts/perf/frameworks.go.tmpl) use the pinned routers and
encode every response on demand. Echo sends JSON v2 bytes with `JSONBlob`
to avoid a trailing newline. Gin and Goravel specify the JSON media type
explicitly. Laravel Go's kernel always supplies a request ID. The adapter
forwards the fresh ID from the shared generator to the kernel so it can
reuse it. The basic profile has no application metrics or host policy.

The monitored net/http handlers share Shanraq's production policy and
monitor. Fiber uses [native middleware](../scripts/perf/native.go.tmpl)
with the same ID generator, duration histogram, status, byte and in-flight
counters through the `shanraq_perf` build tag. Every basic adapter takes one
ID at a time from the shared generator. All monitored adapters, including
Fiber, reserve IDs in the same sequence of up to 1, 8 and 32 per refill.
Every request receives one fresh ID. All use the same read,
write and idle timeout settings where supported. The bounded path
uses its own connection deadline. Internal parsing, router, kernel and
serialization costs are part of each result. The checks cover these GETs
only. They do not certify equivalent handling of writes, TLS or other inputs.

The [preflight](../scripts/perf/native_test.go.tmpl) checks the full roster,
transport selection, two item IDs, the list, allowed and rejected hosts,
ID rotation and every monitored server's totals. The same client validates
each measured response for HTTP/1.1, status, persistence, exact JSON bytes,
content length, media type, ID format and header set. A mismatch stops the
run. On macOS the script requires AC by default. To run on battery, set
`BENCH_ALLOW_BATTERY=1`. It checks the power source and rejects a change
or active Low Power Mode at profile boundaries. It replaces the local reports only after both profiles finish.

A client and a single server run in separate processes with
`GOMAXPROCS=2` each. Each route gets 36 fresh starts per server per
profile. Cold timings cover the first response with and without process
startup. After a second ID probe, each warm batch shares 500 warmup and
10,000 timed requests across 1, 8, 32 or 128 workers. For each route,
every server occupies each position once with each worker count first.
Compare the median across **all 36 rounds**, alongside minimum, maximum,
median absolute deviation, p50, p95, p99 and server memory per request.
Client scheduling and validation contribute to elapsed time.

The JSON identifies this contract as `matched-get-id-v3` and includes
each round and a `-dirty` revision for a modified checkout. Inspect
`bin/perf/matched-modules.txt` for versions. Keep local diagnostics
separate from published results. Earlier three-server `native-basic.json`
omitted IDs. The older `native.json` mixed monitored Shanraq with basic
Fiber. Neither is a baseline for ranking the nine configurations.

Compare the same typed lookup, host checks, request IDs and metrics across
Go's standard server, the read-only server and the experimental
[mixed backend](production.md#mixed-http-backend). The benchmark calls these
configurations `Standard`, `Read` and `Native`. The TCP numbers include
client work, including validation of the response body and headers.

```sh
go test -run '^$' -bench '^BenchmarkTypedProductionHTTP$/.*/^Cold$' -benchtime=100x -count=5 -cpu=4 -benchmem ./cmd/perf
go test -run '^$' -bench '^BenchmarkTypedProductionHTTP$/.*/^Warm' -benchtime=800ms -count=5 -cpu=4 -benchmem ./cmd/perf
go test -run '^$' -bench '^Benchmark(Monitored|Native)LookupLifecycle$' -benchmem ./readhttp
go test -run '^$' -bench '^BenchmarkNativeConcurrent$' -benchmem -cpu=2,4,8 -count=5 ./readhttp
go test -run '^$' -bench '^BenchmarkResponseDelivery$' -benchmem -count=5 ./readhttp
make perf-allocations
```

* `Cold` creates the routes, listener, server and client connection, checks
  one response and closes the server in each iteration.
* `Warm` reuses a connection per worker with a stable public header block.
  `WarmCookie` sends a cookie on every request. On the mixed backend this
  exercises the handoff on each connection's first request and standard
  HTTP processing thereafter.
* The lifecycle benchmarks replay alternating IDs through the server loop
  without TCP or a client. The allocation check includes the first request
  in each group of 1,024. The average budgets are 2.14 allocations per
  monitored native wildcard lookup and 2.15 for a bare ServeMux without
  middleware. A separate monitored `/catalog` test allows 0.13 allocations
  per request. It alternates the returned values on the same path and
  checks every response. These budgets describe allocations in the replay,
  not bytes on the wire or TCP throughput.
  The bare memory fixture has no ID layer and differs from the TCP basic profile.
* `BenchmarkResponseDelivery` times HTTP framing and transfer to an
  in-memory sink at 11 bytes, 232 bytes and 4 KiB. It excludes JSON
  encoding, sockets and the HTTP client.
* `BenchmarkNativeConcurrent` replays one independent connection per
  worker against a shared router and monitor. It checks each reply in
  memory. Compare its cost per operation separately from TCP throughput,
  which also depends on client capacity and socket scheduling.

Run on an otherwise idle machine. Compare the median and spread of all
samples per scenario. Check actual traffic with your proxy before rollout,
since a single additional header can change the transport for a connection.

## Run a load test

From the checkout, run `make perf`. Open the [performance report viewer](http://localhost:8080/docs#performance)
on the documentation site (`make run`) and select `bin/perf/current.json`.
The viewer reads the file locally in your browser. It can rank each group
by throughput or latency. The bundled samples are reference measurements.

| Command | Purpose | Output in `bin/perf/` |
| --- | --- | --- |
| `make perf` | Run the four Shanraq HTTP workloads | `current.json` |
| `make perf-baseline` | Record a local reference before editing | `baseline.json` |
| `make perf-check` | Measure the working tree and compare to that reference | `current.json` |
| `make perf-ci` | Compare with the first parent commit on the same machine | `reference.json`, `candidate.json` |
| `make perf-scheduler` | Alternate server GOMAXPROCS at a fixed arrival rate | `scheduler.*/` |
| `make perf-network` | Check HTTP/1.1 and HTTP/2 on loopback with direct TLS and two proxy backends | `network-*.json` |
| `make perf-small` | Compare short JSON request cost and 256 B TCP latency | `small.txt` |
| `make perf-transport` | Compare verified GET, monitored string and HEAD transfers over TCP | `transport.txt` |
| `make perf-soak` | Track missed arrivals, tail latency, heap and GC on a fixed schedule | `soak.json` |
| `make perf-tail` | Compare persistent TCP p99 and p99.9 for small and mixed responses | `tail.txt` |
| `make perf-phases` | Trace connection, handler and response latency on one clock | Console |
| `make perf-stability` | Compare loopback server revisions at 1, 8, 32 and 128 clients | `read-stability.json` |
| `make perf-transfer` | Measure fixed-size response transfers and allocations over TCP | Console |
| `make perf-lifecycle` | Replay typed JSON requests with four context usage patterns | Console |
| `make perf-parser` | Measure request scanning and creation of handler-owned requests | Console |
| `make perf-fiber` | Compare both Shanraq server configurations and Fiber in separate processes | `fiber.json`, `fiber-modules.txt` |
| `make perf-cold` | Measure JSON route construction and trace fresh HTTP connections separately | `cold.json`, `fiber-modules.txt` |
| `make perf-production` | Measure cold and warm TCP requests with the host policy and monitor enabled | Console |
| `make perf-bounded-pair` | Compare two revisions of the same monitored bounded app at 1, 8, 32 and 128 clients | `bounded-pair.json` |
| `make perf-lookup-pair` | Compare monitored GetJSON routes on both transports | `lookup-pair.json` |
| `make perf-mixed-pair` | Compare typed and ordinary GETs on mixed routers | `mixed-pair.json` |
| `make perf-production-pair` | Compare two revisions on both monitored transports in separate processes | `production-pair.json` |
| `make perf-routing` | Compare two revisions with the same generated routes and HTTP middleware | `routing.json` |
| `make perf-scale` | Compare two revisions at 1, 8, 32 and 128 concurrent HTTP clients | `scale.json` |
| `make perf-generated` | Compare the same generated application with and without its typed JSON encoder | `generated.json` |
| `make perf-pair` | Compare cold and warm runs of two Shanraq revisions offline | `pair.json` |
| `make perf-independent` | Compare cold and warm runs against pinned releases | `independent.json`, `modules.txt` |
| `make perf-frameworks` | Compare nine servers on one parameterized JSON route | `frameworks.json` |
| `make perf-postgres-scale` | Measure fresh pool connections, concurrent reads and committed writes | `postgres-scale.json` |
| `make perf-postgres` | Exercise generated HTTP handlers against a temporary PostgreSQL database | `postgres.json` |
| `make perf-profile` | Profile the four server handlers in isolation | CPU and memory profiles, binary and text summaries |
| `make perf-network-io` | Check TCP responses, then time first and warm exchanges at 16 KiB and concurrent transfers at 16 and 64 KiB | Console |
| `make perf-network-trace` | Count server read, write and writev entries in unwrapped TCP traces | `network-trace/` and console |
| `make perf-profile-http` | Separate monitored lookup costs from TCP server stacks | `http-profile/` profiles and summaries |

Use the same workload settings for local baseline and candidate runs.

```sh
make perf-baseline PERF_ARGS="-workers 8 -warmup 500 -requests 15000 -runs 7"
# Make a change, then repeat on the same machine.
make perf-check PERF_ARGS="-workers 8 -warmup 500 -requests 15000 -runs 7 -tolerance 20"
```

The [load generator](../cmd/perf/) starts disposable loopback servers on
ports assigned by the OS. It never accepts a target URL. Each worker sends
one HTTP/1.1 request at a time, reusing connections. Defaults are eight
workers, 200 warmup requests, 5,000 measured requests and five rounds.
Counts are totals per case per round. All workers finish warmup before the
timed batch starts. Cases rotate their starting order between rounds.
Each request has a five-second timeout. A transport failure, redirect,
unexpected status, wrong media type or mismatched body fails the run.
The harness trims outer whitespace before comparing the response bytes.

Throughput is the completed request count divided by batch wall time.
Latency includes request creation, network, body reading and validation.
The p50, p95 and p99 values use nearest rank in microseconds. For example,
p95 is the time within which 95% of the sample completed. Each JSON report
retains the per-round summaries. The console and viewer show the median
of each statistic across rounds. They do not pool percentiles.

Client and server share one computer. This closed-loop test sends fewer
requests during a slowdown. It does not model an independent arrival rate,
a remote database, TLS or production capacity. Keep CPU load and power
settings consistent. Compare runs from the same machine and settings.

## Cold and warm HTTP benchmarks

[Explore the matched comparison](https://shanraq.com/benchmarks) on Apple M2,
Go 1.27.5, darwin/arm64, `GOMAXPROCS=2` per process, AC power with Low Power Mode off.
[Source e5e59edc](https://github.com/DauletBai/shanraq.com/tree/e5e59edceb3df5acbb533837de86b817bba25cc9) · 17 December 2026.
Run `make perf-native` to measure both [profiles](#mixed-http-transport).
The two bounded reads use HTTP/1.1 on loopback. The measurements exclude
proxy overhead, TLS, storage and authentication. Compare rows within a
profile. The two profiles ran sequentially.

Warm `GET /items/42`, eight workers. Throughput ranges include all 36 rounds.
The p99 column is the median of 36 per-round p99 values. The last two columns
show median server allocations including transport overhead.

| Profile | Server | Min req/s | Median req/s | Max req/s | p99 µs | B/req | Alloc/req |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| basic | Fiber-v3.7.0 | 95,002 | 116,939 | 123,020 | 273.35 | 76.45 | 3.03 |
| basic | shanraq readhttp | 86,915 | 113,764 | 118,977 | 280.23 | 1012.69 | 8.07 |
| basic | net/http | 69,169 | 98,265 | 100,849 | 297.88 | 2382.36 | 25.04 |
| basic | Gin-v1.12.0 | 75,658 | 97,191 | 100,250 | 297.58 | 2382.54 | 25.04 |
| basic | Echo-v5.5.0 | 87,417 | 97,096 | 99,889 | 298.21 | 2366.46 | 24.04 |
| basic | Chi-v5.5.0 | 61,279 | 95,577 | 98,942 | 305.40 | 3071.32 | 28.05 |
| basic | Goravel-Gin-v1.18.1 | 58,794 | 90,578 | 93,628 | 310.60 | 3650.76 | 47.07 |
| basic | Laravel-Go-v0.3.0 | 57,276 | 81,650 | 83,898 | 363.98 | 6467.42 | 57.07 |
| monitored | shanraq readhttp | 57,446 | 107,493 | 112,170 | 293.04 | 96.45 | 2.06 |
| monitored | Fiber-v3.7.0 | 75,183 | 105,401 | 114,353 | 294.56 | 76.53 | 3.03 |
| monitored | Echo-v5.5.0 | 54,141 | 86,837 | 89,823 | 332.56 | 2927.68 | 24.05 |
| monitored | net/http | 71,781 | 86,625 | 91,019 | 333.40 | 2943.25 | 25.05 |
| monitored | Gin-v1.12.0 | 58,542 | 86,574 | 90,606 | 332.60 | 2943.42 | 25.05 |
| monitored | Chi-v5.5.0 | 71,404 | 86,224 | 89,442 | 334.33 | 3631.98 | 28.05 |
| monitored | Goravel-Gin-v1.18.1 | 63,832 | 81,198 | 83,723 | 347.35 | 4212.74 | 47.09 |
| monitored | Laravel-Go-v0.3.0 | 59,640 | 70,552 | 73,498 | 423.17 | 8166.94 | 62.09 |

**Separate transport check.** The same Shanraq application, routes and
policy ran with Go's standard transport forced. These samples are
excluded from the ranking.

| Profile | Server | Min req/s | Median req/s | Max req/s | p99 µs | B/req | Alloc/req |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| basic | shanraq net/http | 67,857 | 98,804 | 102,020 | 298.90 | 2334.21 | 21.04 |
| monitored | shanraq net/http | 58,135 | 87,906 | 92,961 | 328.29 | 2558.73 | 20.05 |

Both downloads include cold starts, both routes and all four client counts.

- [Basic JSON](../cmd/site/static/benchmarks-basic.json) · SHA-256 `c3fc439f1d2d4e2fa6a2b9034a0563a79f300d3af834047ec840ea7c159fa153`
- [Monitored JSON](../cmd/site/static/benchmarks-monitored.json) · SHA-256 `412478cd118e49830bd59aa6b5e2b6f468508c880e73a2ab567712d350f7b9c2`

### High concurrency and tail latency

[Inspect all servers at 128 workers](https://shanraq.com/benchmarks?workers=128&metric=p99_us).
Each row below summarizes all 36 warm Shanraq rounds at one load level.
Each route uses the native path under the matched request contract.
The latency columns describe the spread of round p99 values in milliseconds.

| Profile | Route | Workers | Median req/s | Min p99 (ms) | Median p99 (ms) | Max p99 (ms) |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| basic | `/items/42` | 32 | 124,423 | 1.191 | 1.273 | 3.329 |
| basic | `/items/42` | 128 | 123,934 | 2.480 | 2.696 | 4.504 |
| basic | `/items` | 32 | 126,493 | 1.189 | 1.267 | 1.616 |
| basic | `/items` | 128 | 123,711 | 2.465 | 2.686 | 4.353 |
| monitored | `/items/42` | 32 | 110,491 | 1.303 | 1.395 | 2.250 |
| monitored | `/items/42` | 128 | 106,362 | 2.600 | 2.912 | 4.215 |
| monitored | `/items` | 32 | 109,915 | 1.269 | 1.393 | 1.781 |
| monitored | `/items` | 128 | 106,661 | 2.663 | 2.923 | 29.837 |

The [paired tests](benchmarks/native-vii.md) compare reader reuse with
the preceding implementation and measure a separate build with the
waiting standard server disabled. In a one-request connection replay,
allocated bytes fell from 8,218 to 4,025 with reader reuse. On persistent
connections the replay still used 96 bytes per request. Disabling the
waiting server changed median throughput by −0.81% to +0.52% across
eight cases. All published builds retain the handoff.

To compare the current tree with the preceding implementation of the
same bounded routes, run the following from a clean checkout.

```sh
PERF_BASE=b3fcb4c make perf-bounded-pair
go test -run '^$' -bench '^BenchmarkNative(Burst|Concurrent)$' -cpu=4 -benchmem -count=6 ./readhttp
```

The pair test builds two servers with the same harness. Both use the
production host policy, request IDs and monitor on loopback. It rotates
the server and worker order over eight rounds per route. Each round
measures eight fresh starts, then 500 warmup and 10,000 timed requests
per worker level on the last process. Save `bin/perf/bounded-pair.json`
before repeating. Compare the median of round p99s and the worst round
separately. Neither is a pooled percentile. Use the same power settings,
Go toolchain and machine for both sides. This diagnostic covers two
Shanraq revisions only. Use `make perf-native` for the cross-framework
comparison.

The replay tests isolate allocation and handler costs from network I/O.
For `NativeBurst` one operation covers an entire simulated connection
with 1, 4 or 128 requests. For `NativeConcurrent` it covers one request
on a persistent connection. Both alternate item IDs across repeated
requests and verify the response. The mixed server reuses a buffered
reader across connections only
when the original worker retains ownership through shutdown. It drops
socket references and clears read-ahead storage before reuse. If the
standard server takes over, it keeps the original buffer for as long
as it needs the unread bytes.

### Earlier nine-server protocol

[Explore the earlier charts](https://shanraq.com/benchmarks?sample=current) or download
[all six Apple M2 runs on AC power](../cmd/site/static/benchmarks-current.json).
Shanraq maintains the harness. Each run uses a single binary for all nine
configurations. The [Linux CI report](benchmarks/current.md) identifies the
measured commit, GitHub Actions run and digest of the [CI JSON](../cmd/site/static/benchmarks.json).
[View Linux separately](https://shanraq.com/benchmarks?sample=ci).
Hardware and scheduler load can change between runs.

The temporary module pins OpenTelemetry core and tracing to 1.45.0 and
the log API to 0.20.0 for compatibility with Goravel's logging SDK.
Tracing and log exporters are inactive.

Use Bash, Git, Make and Go 1.27.5 on Linux or macOS with Go proxy access.
On macOS, check `pmset -g batt` and `pmset -g custom` before measuring.
The comparison targets print the current power source when `pmset` is
available and warn if the Mac is on battery. Check again after the run.
Keep runs with power changes separate from steady AC measurements.

Check out the commit linked in the results in a clean clone, then run
`make perf-independent`. The [chart page](https://shanraq.com/benchmarks)
includes the exact checkout command.

Choose **Open local JSON** on the charts page to inspect your own
`bin/perf/independent.json`. Your browser reads the file locally. Use
**Return to selected run** to return to the selected public report.

The [build script](../scripts/perf/frameworks.sh) builds Shanraq from the clean checkout
and pins the other servers in a disposable module. It verifies the local
replacement and dependency versions in the binary. CI archives
`modules.txt` and `independent.json` and prepares a reviewable snapshot patch.
To refresh manually, use the SHA-256 printed by the CI comparison job.

```sh
make perf-snapshot REPORT=/absolute/path/to/independent.json SHA256="$digest"
```

Set the digest variable to the 64 hex digits before running the command. This validates all
groups and updates the Linux CI chart and its documentation together. Review the
diff and publish the site from the same commit as the updated report.
The version on the chart identifies the measured source, which precedes
the publication commit. This HTTP workload excludes database operations.
See [PostgreSQL under load](#database-and-high-load-engineering) and
[concurrent clients](#concurrency-and-scalability) for those measurements.

### Protocol

The [driver](../scripts/perf/independent.go.tmpl) rotates server order across
seven rounds, shifting the starting server by one position each time. Each server and route gets a
fresh child process per round. Only one server listens at a time. The
client and child each use `GOMAXPROCS=2`. Both share a Linux runner in CI. The report records its CPU and platform.

- **Cold** records the first verified request over a fresh loopback TCP
  connection. `first_us` starts before the client builds that request.
  `launch_us` starts just before starting the server process and ends at the
  same response. It includes initialization of all packages linked into the
  shared benchmark binary, setup of the selected server and control pipe
  overhead. Treat this as a harness measurement. Standalone binaries can
  have different startup costs. OS caches stay intact. No health check or
  other HTTP request precedes the cold sample.
- **Warm** follows the cold request and a correctness probe with a different
  ID. One and eight workers take turns going first. Each group gets a new
  transport, 500 untimed requests and 10,000 timed requests on persistent
  connections. Seven rounds yield 126 cold samples and 2,520,000 timed warm
  requests across both routes. Failed responses invalidate the report.
- **Allocations** use the server process's `runtime.MemStats` counters just
  after warmup and after the timed batch. Deltas in `TotalAlloc` and
  `Mallocs` are divided by 10,000. They include HTTP, background runtime work
  and a small amount of control traffic. These are allocation rates, distinct
  from resident memory or peak heap size.

The [adapters](../scripts/perf/frameworks.go.tmpl) extract the path ID for
`GET /items/42` and serialize an in-memory list of 20 IDs for `GET /items`.
Each response sets the nosniff header. Shanraq uses its Mux and JSON handler.
Chi and net/http use Go's JSON v2 encoder. Gin, Echo, Fiber, Goravel and Laravel Go use
their respective JSON helpers. Goravel uses its Gin driver without global
middleware. [Laravel Go](https://github.com/laravel/go-framework) v0.3.0
uses its production web kernel, router and JSON response helper with a discard
logger. Earlier seven-server reports omit Laravel Go. Run the current harness
to measure both Shanraq configurations alongside the other seven servers. Fiber uses its native HTTP stack. This compares those complete
paths, including serialization. It cannot isolate router speed.

Use the [Linux CI medians](benchmarks/current.md) and inspect each range
before drawing conclusions. For a capacity estimate test your own workload
with TLS, authentication and database access.

### Apple M2 ranges on 17 December 2026

[Measured commit 3dd1c3f](https://github.com/DauletBai/shanraq.com/tree/3dd1c3f9d25bfba86e8f9ac85d4768164cfd0fc1) · Go 1.27.5 · darwin/arm64 · GOMAXPROCS=2 per process.
[Six runs on AC power](../cmd/site/static/benchmarks-current.json) · SHA-256 `25b2a33932f59d3e498a4eb41a5f0b24a039003340b809d382998ee76e41b2c2`

We checked AC power before and after each run. Low Power Mode was disabled
on AC. These six runs include 756 fresh starts and 15,120,000 timed warm
requests across nine configurations, two routes and two worker counts.
Each warm batch has 500 warmups and 10,000 verified requests.

**[Peak throughput](https://shanraq.com/benchmarks)** · Warm requests/s for
`GET /items/42` with eight workers. Each row uses its highest observed
batch in the same 42 rounds. Peaks can occur in different runs.
They describe short bursts. Use medians to compare typical performance.

| Server | Peak | Median | Run | Round |
| --- | ---: | ---: | ---: | ---: |
| Fiber-v3.7.0 | 123,907 | 117,694 | 1 | 4 |
| shanraq readhttp | 120,284 | 117,056 | 6 | 4 |
| shanraq net/http | 107,107 | 102,318 | 4 | 6 |
| net-http | 104,574 | 101,188 | 2 | 6 |
| Gin-v1.12.0 | 104,156 | 100,752 | 1 | 1 |
| Echo-v5.5.0 | 103,573 | 100,795 | 1 | 1 |
| Chi-v5.5.0 | 100,819 | 98,793 | 4 | 1 |
| Goravel-Gin-v1.18.1 | 94,867 | 93,258 | 1 | 1 |
| Laravel-Go-v0.3.0 | 84,395 | 81,975 | 2 | 3 |

**[Featured run 6 of 6](https://shanraq.com/benchmarks?sample=current&run=best)** · Warm requests/s with eight workers.

The selection rule for the repeat test was the highest seven-round median
for the default Shanraq server on `GET /items/42`. Every row uses the same
run. This selection favors Shanraq. Use the full series below to compare
servers. The selected run stays fixed when switching routes, metrics,
workers or servers.

| Server | /items/42 min | Median | Max | /items min | Median | Max |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Fiber-v3.7.0 | 108,968 | 119,046 | 121,511 | 114,095 | 116,192 | 119,430 |
| shanraq readhttp | 116,678 | 117,749 | 120,284 | 115,051 | 118,455 | 118,891 |
| shanraq net/http | 101,256 | 104,081 | 105,046 | 99,762 | 102,102 | 102,955 |
| Gin-v1.12.0 | 99,989 | 101,700 | 103,601 | 76,470 | 96,073 | 97,966 |
| net-http | 100,506 | 101,477 | 102,313 | 95,118 | 96,371 | 97,589 |
| Echo-v5.5.0 | 99,191 | 100,864 | 103,206 | 91,662 | 96,394 | 97,507 |
| Chi-v5.5.0 | 75,863 | 99,143 | 100,476 | 88,136 | 96,163 | 97,430 |
| Goravel-Gin-v1.18.1 | 90,617 | 93,837 | 94,508 | 88,381 | 90,316 | 91,526 |
| Laravel-Go-v0.3.0 | 68,980 | 83,089 | 83,499 | 77,881 | 79,035 | 80,121 |

**[All 42 rounds](https://shanraq.com/benchmarks?sample=current&run=all)** · Warm requests/s with eight workers.
The median averages the 21st and 22nd sorted observations for each cell.

| Server | /items/42 min | Median | Max | /items min | Median | Max |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Fiber-v3.7.0 | 81,576 | 117,694 | 123,907 | 73,992 | 112,795 | 119,430 |
| shanraq readhttp | 82,534 | 117,056 | 120,284 | 65,320 | 116,810 | 119,782 |
| shanraq net/http | 71,619 | 102,318 | 107,107 | 74,207 | 101,150 | 104,801 |
| net-http | 72,712 | 101,188 | 104,574 | 72,983 | 96,201 | 97,893 |
| Echo-v5.5.0 | 59,128 | 100,795 | 103,573 | 61,313 | 95,793 | 100,586 |
| Gin-v1.12.0 | 61,885 | 100,752 | 104,156 | 74,480 | 95,653 | 101,743 |
| Chi-v5.5.0 | 75,863 | 98,793 | 100,819 | 86,336 | 95,032 | 97,430 |
| Goravel-Gin-v1.18.1 | 67,344 | 93,258 | 94,867 | 61,493 | 89,079 | 92,669 |
| Laravel-Go-v0.3.0 | 68,436 | 81,975 | 84,395 | 63,419 | 78,543 | 81,193 |

**Cold first request in microseconds** across all 42 rounds, including connection and validation.

| Server | /items/42 min | Median | Max | /items min | Median | Max |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| shanraq net/http | 266.62 | 314.54 | 1,077.29 | 266.58 | 304.08 | 648.04 |
| shanraq readhttp | 260.62 | 320.29 | 673.17 | 269.00 | 310.65 | 601.00 |
| Chi-v5.5.0 | 283.71 | 346.88 | 624.08 | 290.08 | 356.35 | 642.88 |
| net-http | 293.88 | 347.08 | 451.00 | 283.83 | 348.96 | 411.21 |
| Fiber-v3.7.0 | 297.12 | 355.90 | 672.83 | 308.54 | 350.25 | 622.04 |
| Gin-v1.12.0 | 283.71 | 361.90 | 476.08 | 292.96 | 363.60 | 573.54 |
| Echo-v5.5.0 | 311.67 | 363.56 | 516.17 | 316.67 | 361.88 | 575.88 |
| Laravel-Go-v0.3.0 | 313.79 | 366.69 | 665.33 | 307.75 | 373.33 | 711.04 |
| Goravel-Gin-v1.18.1 | 366.79 | 405.77 | 837.46 | 348.33 | 423.33 | 6,690.50 |

**Warm throughput by run** · Median requests/s for `GET /items/42` with eight workers.

| Run | shanraq net/http | Fiber | shanraq readhttp |
| --- | ---: | ---: | ---: |
| 1 | 102,460 | 117,210 | 116,811 |
| 2 | 101,940 | 112,354 | 115,813 |
| 3 | 96,871 | 116,882 | 110,340 |
| 4 | 102,274 | 119,595 | 119,294 |
| 5 | 102,560 | 118,957 | 117,866 |
| 6 | 104,081 | 119,046 | 117,749 |

The experimental server only accepts bounded GET and HEAD requests
behind a trusted local proxy. The [monitored comparison](benchmarks/production-transport.md)
includes host checks, request IDs and metrics, which the plain routes
exclude. The release candidate binaries predate this development snapshot.

### Apple M2 ranges on 16 December 2026

[Measured commit 5cc7979](https://github.com/DauletBai/shanraq.com/tree/5cc797960d97eeda5a23edc1172df0edfea60119) · Go 1.27.5 · darwin/arm64 · GOMAXPROCS=2 per process.
[Three full runs](../cmd/site/static/benchmarks-dec16.json) · SHA-256 `0a535fc2312ef7c185e7deef42ad15c9beeeb3c6a9ff9095f885dd064dacb2cc`

All nine servers ran seven rounds per run on each route. This covers
378 cold starts and 7,560,000 timed warm requests across both worker
counts. The tables use eight workers. The median is the 11th of 21
observations. Each observation covers 10,000 verified requests after
500 warmups. The extremes show variability on this machine. They do
not estimate sustained production capacity. The Linux CI report and
the 15 December archive remain separate.

**Warm throughput in requests per second** ranked by median for one item.

| Server | /items/42 min | Median | Max | /items min | Median | Max |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Fiber-v3.7.0 | 89,594 | 118,264 | 121,324 | 103,003 | 115,727 | 119,231 |
| shanraq readhttp | 57,735 | 117,432 | 119,532 | 98,105 | 116,837 | 120,476 |
| shanraq net/http | 95,073 | 103,452 | 105,163 | 74,740 | 100,932 | 103,755 |
| Echo-v5.5.0 | 89,122 | 101,650 | 104,357 | 85,359 | 96,090 | 98,766 |
| net-http | 90,767 | 101,287 | 103,164 | 77,094 | 96,419 | 99,576 |
| Gin-v1.12.0 | 77,313 | 100,343 | 103,557 | 66,777 | 95,619 | 97,473 |
| Chi-v5.5.0 | 75,686 | 98,905 | 101,342 | 80,872 | 95,401 | 98,706 |
| Goravel-Gin-v1.18.1 | 88,676 | 93,636 | 95,970 | 83,511 | 90,050 | 93,593 |
| Laravel-Go-v0.3.0 | 72,219 | 82,652 | 84,660 | 63,669 | 78,535 | 81,375 |

**Cold first request in microseconds** including connection and validation.

| Server | /items/42 min | Median | Max | /items min | Median | Max |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| shanraq net/http | 240.21 | 317.42 | 967.96 | 240.17 | 308.33 | 421.79 |
| net-http | 285.79 | 344.38 | 680.25 | 290.79 | 333.67 | 389.42 |
| Chi-v5.5.0 | 302.42 | 360.79 | 442.92 | 280.92 | 347.33 | 372.25 |
| Gin-v1.12.0 | 329.67 | 357.29 | 570.50 | 342.54 | 361.71 | 597.88 |
| Echo-v5.5.0 | 315.88 | 368.00 | 536.71 | 324.00 | 356.21 | 727.92 |
| Fiber-v3.7.0 | 290.96 | 360.88 | 740.96 | 299.33 | 333.75 | 509.12 |
| Goravel-Gin-v1.18.1 | 364.08 | 410.08 | 589.29 | 361.08 | 425.62 | 500.67 |
| Laravel-Go-v0.3.0 | 325.33 | 355.75 | 456.00 | 335.08 | 374.46 | 748.58 |
| shanraq readhttp | 297.38 | 321.33 | 421.88 | 278.46 | 317.83 | 555.75 |


### Apple M2 peaks and medians on 15 December 2026

[Browse the 15 December archive](https://shanraq.com/benchmarks?sample=peak)
or [download all six earlier runs](../cmd/site/static/benchmarks-peak.json).

15 December 2026 · Apple M2 · darwin/arm64 · Go 1.27.5 · eight logical CPUs ·
`GOMAXPROCS=2` per process. The table covers warm loopback HTTP with eight
workers and no TLS, database or application middleware. Every result uses
the same two routes, pinned dependencies and measurement protocol.

- Runs 1–2 used [a6b0323](https://github.com/DauletBai/shanraq.com/tree/a6b0323cb264ce41e5a161ce3a125ec885e7b049).
  [Runs 3–6](https://shanraq.com/benchmarks?sample=latest) used
  [13786a9](https://github.com/DauletBai/shanraq.com/tree/13786a9e4002813e677154af1b56f695abf4f509).
  The [diff](https://github.com/DauletBai/shanraq.com/compare/a6b0323...13786a9)
  changes only the site and documentation. The server implementations,
  benchmark code and module files are identical. Linux results stay separate.
- Six runs of seven rounds give 42 observations per configuration, route
  and worker count. Across all six runs, 9 servers × 2 routes × 42 rounds
  yield **756 cold starts**. Two worker counts and 10,000 timed requests
  per batch yield **15,120,000 timed warm requests**. The four additional
  runs alone account for 504 cold starts and 10,080,000 timed warm requests.
- **Peak** is the highest measured requests/s for a complete batch of
  10,000 verified requests, selected independently for every row and route.
  **Run.round** identifies that batch in the JSON, counting from 1.
  Peaks may occur at different times and do not predict sustained capacity.
- **Median** averages the 21st and 22nd sorted observations. All calculations
  use unrounded data. Rates are rounded to whole requests/s for display.
  Use medians to compare typical performance. The chart also shows cold
  starts, latency, allocations and one-worker results. Each metric is
  calculated independently, so the latency median need not describe the peak batch.

| Server | /items/42 peak | Median | Run.round | /items peak | Median | Run.round |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| shanraq net/http | 106,370 | 61,774 | 2.3 | 102,481 | 63,122 | 2.2 |
| net-http | 103,272 | 64,565 | 2.4 | 98,944 | 60,431 | 2.3 |
| Chi-v5.5.0 | 100,719 | 64,164 | 2.6 | 97,951 | 61,156 | 2.5 |
| Gin-v1.12.0 | 102,602 | 63,530 | 2.2 | 97,525 | 58,587 | 2.3 |
| Echo-v5.5.0 | 105,503 | 65,540 | 2.5 | 100,214 | 60,873 | 1.1 |
| Fiber-v3.7.0 | 119,814 | 77,164 | 1.2 | 117,742 | 73,731 | 1.2 |
| Goravel-Gin-v1.18.1 | 95,253 | 60,227 | 2.2 | 92,132 | 58,287 | 1.1 |
| Laravel-Go-v0.3.0 | 84,204 | 49,572 | 1.1 | 80,504 | 46,065 | 2.7 |
| shanraq readhttp | 118,839 | 75,041 | 1.7 | 117,940 | 75,748 | 2.4 |

All eight-worker peaks in this table came from runs 1–2. Runs 3–6 did
not repeat the six-figure rates. For `GET /items/42` with eight workers
the four additional runs yielded 68,012 peak and 59,276 median requests/s
for Shanraq, 78,962 and 67,750 for Read, and 78,457 and 72,998 for Fiber.
The change affected multiple servers. These measurements do not establish
the cause. Use the full distribution when planning further tests.

[Raw JSON array in run order](../cmd/site/static/benchmarks-peak.json) ·
SHA-256 `e765117351dc34a1ceca0e17f4e7a7cd660949c0efb82716c7344b5a3f213d6b`

To repeat, follow **Reproduce this run** on the [combined chart](https://shanraq.com/benchmarks).
Use one machine and a clean checkout. Run `make perf-independent` twice
on the first revision and four times on the second. Save each report
before the next run overwrites it. To inspect a new set of results from
one revision, save four or six reports in chronological order as a JSON
array and choose **Open local JSON**. Only combine measurements from
the same machine and protocol.

### Apple M2 comparison with Fiber

The target for this run was a median warm request rate within 5% of
Fiber v3.7.0 on **each** route with eight clients. The table uses all
seven rounds from [Run 2](../cmd/site/static/benchmarks-m2.json)
at `a6b0323` on Go 1.27.5. Cold measures the first verified request in
microseconds. Latency and allocation columns use eight warm clients.

| Route | Server | Cold µs | 1 client req/s | 8 clients req/s | vs Fiber (8) | p95 µs | p99 µs | B/req | allocs/req |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| /items/42 | shanraq net/http | 323.71 | 25,181 | 103,740 | -11.08% | 172.75 | 295.58 | 2,274 | 20 |
| /items/42 | shanraq readhttp | 318.08 | 29,817 | 116,928 | +0.22% | 154.88 | 283.17 | 1,057 | 8 |
| /items/42 | Fiber | 364.54 | 29,957 | 116,670 | baseline | 149.75 | 281.88 | 49 | 3 |
| /items | shanraq net/http | 309.46 | 25,084 | 100,904 | -11.32% | 173.25 | 296.92 | 2,258 | 19 |
| /items | shanraq readhttp | 327.50 | 28,996 | 115,845 | +1.81% | 154.04 | 278.04 | 1,033 | 7 |
| /items | Fiber | 347.67 | 27,812 | 113,779 | baseline | 155.88 | 284.46 | 289 | 3 |

[Run 1](../cmd/site/static/benchmarks-m2-first.json) put `readhttp.Server`
0.03% behind Fiber on the lookup and 14.25% ahead on the list. Fiber list
throughput ranged from 59,524 to 117,742 requests/s. That spread prompted
a full repeat on the same revision. Run 2 shows a gap below 2% on each
route. The ranges overlap and the order changes between rounds. Treat
these as similar throughput for this workload. Percentages use unrounded
medians. The default server remained over 11% behind on both routes in Run 2.

Compared with the [previous M2 sample](benchmarks/88dea14-macos.json),
`readhttp.Server` went from 11 to 8 allocations per lookup and 10 to 7 per
list in both new runs. Allocated bytes fell from 1,073 to 1,057 and from
1,057 to 1,033 respectively. Fiber still uses substantially less memory
per request. These numbers include HTTP handling without monitoring.
The standard server still uses about 20 and 19 allocations respectively.

The shared record encoder now precomputes field separators and copies short
printable ASCII strings directly when they require no escaping. Other strings
use `jsontext.AppendQuote`. To isolate the handler from network costs, run
`go test -run '^$' -bench BenchmarkReadRoutes -benchmem ./cmd/perf`.

### Experimental readhttp server

In these archived reports **shanraq net/http** used Go's standard HTTP
server. **shanraq readhttp** used the experimental
[readhttp.Server](../readhttp/server.go) with the same Shanraq Mux, typed
handlers and encoder. Both serialize the result on every call. Neither
configuration caches responses or route matches.
The second configuration trades HTTP features for less work per request.
Its benchmark excludes the proxy and measures only the local backend.

On each connection, the first request passes through `http.ReadRequest`.
The server may remember a single canonical header block with a host and
up to four optional fields (User-Agent, Accept, Accept-Encoding and
Accept-Language). Their combined names and values plus the host are
limited to 1,024 bytes. A subsequent GET or HEAD can skip header parsing
only when the entire block, including its terminator, matches byte for
byte in the read buffer. The scanner borrows bytes only until the next
reader operation. On a match it copies the target into an immutable string
before advancing the reader. For paths consisting of slashes and unreserved
ASCII characters, the URL shares one allocation with the request. The first
question mark separates the raw query. A trailing empty query preserves
`ForceQuery`. Other paths, including percent escapes and Unicode, still go
through `url.ParseRequestURI`.

Handlers own every request, URL, header map and value slice they receive.
The [monitored lookup](#monitored-lookup-allocations) path can reuse internal
storage only when none of these objects reached user code. Changed, incomplete,
authenticated or cookie-bearing requests go through the standard parser.
Measure these workloads separately.

The following limits describe the standalone read-only server. For the
mixed server on a container network, see [non-loopback native HTTP](production.md#non-loopback-native-http).

Use the read-only server only on a trusted host behind a local proxy
that terminates TLS, validates HTTP framing, strips hop-by-hop headers and
forwards origin-form HTTP/1.1 requests. Any local process can connect to
the listener. Keep authorization in the application. Register only bounded,
read-only handlers. Applications must explicitly opt into read-only mode.

Use [`shanraq.RunReadOnly`](production.md#read-only-http-backend) to run
a separate service with the same production host checks, monitor and
shutdown settings as `shanraq.Run`. For direct use, set
`readhttp.Server.Handler` to `shanraq.Handler(cfg, routes)` and pass a
loopback TCP listener to `Serve`. The default limit is 512 open connections.
Set `MaxConnections` before serving to change it. Idle sockets count toward
the limit. Excess connections close before parsing. The server supports GET
and HEAD without bodies, a 16 KiB request envelope and at most 100 distinct
header keys. Socket deadlines refresh to 15 seconds at most once per second
between requests. Bound downstream work separately. Contexts are canceled
on handler return or server close. Client disconnects do not cancel work
immediately. `Shutdown(ctx)` closes idle and partially read connections,
lets active responses finish and discards pipelined requests. If the
deadline expires, call `Close` to cancel the remaining work. The framework
runner does this automatically.

Responses are buffered with a 1 MiB body limit. The server computes the
length from the bytes written, including for HEAD, then suppresses the HEAD
body. Use the same handler for GET and HEAD. Oversized bodies cause a 500
and connection close. Requests outside the supported protocol receive a
400 or a closed connection. Use `net/http.Server` for uploads, streams,
upgrades, trailers, HTTP/2 and public listeners.

### Monitored lookup allocations

Both servers use the typed route index to skip speculative ServeMux
lookups for missing paths. Go still confirms each candidate, including
host-specific routes, explicit HEAD routes and more specific patterns.
Redirects, 404s and method errors stay with ServeMux.

On the experimental loopback server, a direct Shanraq monitor may return
one internal request to the same connection after a `GetJSON` lookup.
This trades one retained request per eligible connection for fewer
allocations on repeated requests. The URL and request target are cleared
before the idle wait. Each request still gets a new ID and cancellation scope.
Only simple paths with an exact match to the learned public headers qualify.
The callback receives the context and an immutable string. An error handler
receives a separate clone. Ordinary handlers and outer middleware keep
ownership of the requests they saw, even after returning.

Run the allocation checks and the two local benchmarks from the repository root.
The first benchmark replays alternating IDs through the connection loop without
socket calls. The second isolates routing and middleware on the default path.

```sh
make perf-allocations
go test -run '^$' -bench '^BenchmarkMonitoredLookupLifecycle$' -benchmem -cpu=2 -count=8 -benchtime=200ms ./readhttp
go test -run '^$' -bench '^Benchmark(UnifiedHandler|LookupFallback)$' -benchmem -cpu=2 -count=8 -benchtime=125ms ./cmd/perf
```

Request reuse check, before deferred headers, 17 December 2026, Go 1.27.5, darwin/arm64,
Apple M2, `GOMAXPROCS=2`. The paired TCP harness compared the working
tree before and after these changes. Each build ran eight rounds with
rotating order, separate client and server processes, 500 warmup requests
and 10,000 measured requests per round. The table reports median server
allocations with eight clients. Retained heap and process RSS are separate
measurements.

| Server | GET route | Bytes per request, before → after | Allocations per request, before → after |
| --- | --- | ---: | ---: |
| shanraq net/http | `/items/42` | 2,559 → 2,559 | 20.04 → 20.05 |
| shanraq net/http | `/items` | 2,543 → 2,543 | 19.05 → 19.05 |
| shanraq net/http | `/other/42` | 2,879 → 2,879 | 21.05 → 21.05 |
| shanraq readhttp | `/items/42` | 1,141 → 261 | 6.07 → 3.07 |
| shanraq readhttp | `/items` | 1,117 → 237 | 5.07 → 2.06 |
| shanraq readhttp | `/other/42` | 1,141 → 1,141 | 6.07 → 6.07 |

The ordinary `/other/42` handler receives the full request. The two typed
routes each saved about 880 bytes per warm request on the loopback server.
The first request on a connection still uses the full parser. One list
round had a p99 spike. A separate 16-pair list run did not reproduce it
and measured 1,117 → 237 bytes and 5.07 → 2.07 allocations per request.
Run
`PERF_BASE=<baseline-commit> make perf-mixed-pair` for a committed baseline.

In the separate handler benchmark with only `GET /items/{id}` registered,
the default server's missing-path case fell from 23 to 14 allocations.
An extra trailing slash fell from 19 to 12 and a redirect from 19 to 13.
The successful typed handler stayed at two allocations. These counts
exclude HTTP parsing and the client. Neither test establishes a sustained
throughput improvement.

### Deferred response headers

The loopback transport stores a fresh request ID and a known media type
in dedicated response fields. With the built-in monitor and security
policy directly attached, buffered JSON and HTML can use the prebuilt
browser policy bytes. The host and origin checks still run for every
request. The connection clears the fields before reading the next request.
This path does not cache response bodies or reuse a caller's context.

Calling `Header()` materializes a mutable map on demand, including the
defaults and ID. Middleware can inspect, replace or delete them. Changes
after the response commits leave the serialized header block intact.
Unrecognized media types use the general serializer. The standard server
continues to use Go's response writer and header map.

In a follow-up with the same mixed router, the loopback server allocated
about 144 fewer bytes per response. The table shows median server bytes
per request across eight rounds at eight clients, with 500 warmup and
10,000 verified requests per round. The client ran in a separate process.

| Route | Before | Deferred headers | Allocations per request after |
| --- | ---: | ---: | ---: |
| Typed `GET /items/42` | 261 B | 117 B | 3.06 |
| Typed `GET /items` | 237 B | 93 B | 2.06 |
| Ordinary `GET /other/42` | 1,141 B | 997 B | 6.07 |

The alternating-ID replay without sockets fell from 260 to 116 B per
request. Allocation counts stayed roughly constant. The independent
framework comparison mounts bare routes and skips the production policy.
Use `make perf-mixed-pair` for the monitored paths and the
[framing benchmark](benchmarks/network-io.md) for large responses.

## Production HTTP engine

Run `make perf-production` from the checkout. Both servers handle
`GET /items/42` through the Shanraq mux, typed JSON, a production Host
allowlist, security headers, fresh request IDs and metrics. Access logging
is off. The client checks the status, JSON, content type, nosniff, CSP and
request ID. It shares the process and CPU budget with the server.

- **Cold** starts a fresh handler, listener, server and connection for each
  operation. It measures the first validated response and teardown. Each
  sample averages 150 operations in an already running test process.
- **Warm** uses four workers, each with its own persistent TCP connection.
  One request is outstanding per worker. The one-second Go benchmark
  includes initial connection setup amortized over the batch.
  **WarmCookie** adds a cookie to force full parsing on every request.
- **PolicyHeaders** isolates serialization of an existing mutable header
  map. Read checks every default field, the two supported content types
  and the request ID before reusing fixed HTTP/1.1 bytes. It writes the
  current ID on every response. Extra, repeated or changed headers fall
  back to Go's standard header writer.

### Stage IX measurements

[All seven pairs of samples](benchmarks/production-http-m2.txt) ·
15 December 2026 · Go 1.27.5 · Apple M2 · darwin/arm64 · GOMAXPROCS=4.
Both builds used the same benchmark files. The baseline was `e25c96d`.
Each pair alternated which build ran first. The table shows medians and
the best individual sample for each build. Lower times are better.

| Measurement | Baseline median | IX median | Baseline best | IX best |
| --- | ---: | ---: | ---: | ---: |
| Standard cold (µs) | 281.66 | 255.97 | 256.97 | 233.25 |
| Read cold (µs) | 200.89 | 194.00 | 174.76 | 170.50 |
| Standard warm (requests/s) | 48,473 | 48,553 | 63,836 | 53,208 |
| Read warm (requests/s) | 47,365 | 54,969 | 60,455 | 58,299 |
| Standard warm with cookie (requests/s) | 46,839 | 44,118 | 51,736 | 46,353 |
| Read warm with cookie (requests/s) | 49,131 | 50,251 | 53,884 | 53,513 |
| Read policy headers (ns) | 1,462 | 274.7 | 1,398 | 267.6 |

Header serialization took less time in all seven pairs, with zero measured
allocations in both builds. Read's warm median rose 16.1% on public requests
and 2.3% with a cookie. The new build led in five and four pairs respectively.
Both warm peaks were lower. The unchanged standard server also varied,
especially with cookies. Treat the network differences as local observations.
These runs exclude the proxy, TLS, databases and other frameworks. The
[nine-server comparison](#cold-and-warm-http-benchmarks) uses a separate
workload and different timing boundaries.

## Stage X request parsing

The [parser samples](benchmarks/0a340de-parser-m2.txt) compare `348c3bd`
(IX) and `0a340de` (X) on 15 December 2026. We alternated which build
ran first in seven pairs on Apple M2, darwin/arm64, Go 1.27.5, GOMAXPROCS=4.
Run `make perf-parser` to repeat the parser tests. Each sample uses a
300 ms Go benchmark. Times below are medians.

| Operation | IX (ns) | X (ns) | X bytes/op | Allocations IX → X |
| --- | ---: | ---: | ---: | ---: |
| Scan a buffered public request with a query | — | 60.81 | 0 | — → 0 |
| Read a repeated public header block and check admission | 445.2 | 360.7 | 914 | 5 → 4 |
| Changed Host with cookie | 1,035 | 1,040 | 928 | 8 → 8 |
| Direct `http.ReadRequest` control | 1,307 | 1,314 | 960 | 9 → 9 |

The zero-allocation measurement ends before constructing the handler's
request. The full repeated-header case alternates `/a` and `/b` on the
same connection layout. It took 19.0% less time at the median and saved
16 bytes from the previous 930 bytes per operation. It was faster in all
seven pairs. The changed-header and control paths retained their allocation
counts. An independent scanner benchmark first became available in X.

The same pairs included the [production HTTP workload](#production-http-engine)
for Read on `GET /items/42`. The cold measurement includes initialization
and teardown. The warm measurements include client allocations.

| TCP measurement | IX median | X median | IX best | X best |
| --- | ---: | ---: | ---: | ---: |
| Cold (µs) | 251.59 | 258.28 | 224.02 | 252.83 |
| Warm (requests/s) | 68,661 | 72,241 | 71,838 | 72,674 |
| Warm with cookie (requests/s) | 55,041 | 57,523 | 70,290 | 70,434 |

Warm public throughput rose 5.2% and allocations fell from 40 to 39 per
operation. Cold time increased 2.7%. The first request and the cookie
workload use the standard parser and show how timing varies even outside
the optimized path. Compare builds within this series only.

### Focused Fiber comparison

Run `make perf-fiber` from a clean checkout on Linux or macOS. Use **Open
local JSON** in the benchmark viewer to load `bin/perf/fiber.json`. The
[raw report](benchmarks/0a340de-fiber-m2.json) records the same X revision
and machine with GOMAXPROCS=2. The temporary comparison module pins Fiber
v3.7.0. The framework itself still uses only the Go standard library.

The [independent protocol](#cold-and-warm-http-benchmarks) runs only three
servers here, with identical handlers to their nine-server counterparts.
Each route gets seven fresh processes. First response includes TCP setup
and validation. Warm batches use 500 warmup and 10,000 timed requests.
Throughput columns show median / peak requests per second. Allocation
counts cover the server alone with eight workers. This test excludes
application middleware, TLS and the reverse proxy.

| Route | Server | First response (µs, median) | 1 worker | 8 workers | Allocations/req |
| --- | --- | ---: | ---: | ---: | ---: |
| `/items/42` | shanraq net/http | 369.0 | 15,944 / 17,684 | 69,834 / 79,605 | 20.01 |
| `/items/42` | shanraq readhttp | 414.2 | 20,450 / 21,496 | 78,980 / 89,945 | 7.00 |
| `/items/42` | Fiber-v3.7.0 | 520.5 | 20,295 / 21,346 | 86,629 / 89,493 | 3.00 |
| `/items` | shanraq net/http | 383.4 | 15,855 / 17,385 | 69,886 / 76,982 | 19.01 |
| `/items` | shanraq readhttp | 393.2 | 19,102 / 21,060 | 83,184 / 89,479 | 6.00 |
| `/items` | Fiber-v3.7.0 | 417.6 | 18,827 / 19,524 | 78,623 / 88,845 | 3.00 |

At eight workers Read led Fiber by 5.8% on the list and trailed by 8.8%
on the single record at the median. The one-worker medians were within
1.5%. Fiber allocated less memory on both routes. These results apply to
the tested local workloads and do not establish a general ranking.

## Stage XI request lifecycle

Read gives each request a distinct context. Checking `Err`, `Deadline` or
`Value` can use the connection state while the handler is running. A call
to `Done`, including one made by `context.WithTimeout`, creates a standard
cancellable child. Once observed, its channel stays the same. Returning
from the handler or unwinding a panic cancels outstanding work. Forced
closure still cancels the connection and its children.

A connection now allocates 32 single-use scopes together. Each starts
with a pointer to the connection's shared state. The first caller of
`Done` to publish a child wins. Other callers discard their temporary
children and use the same channel. If the handler finishes first, later
callers see an already canceled context. Holding an old scope cannot
expose a later request. No scope contains a request body, header map
or socket buffer. If a handler observes `Done`, the next seven
requests on that connection use `context.WithCancel` directly before Read
tries delayed initialization again. This limits the overhead for workloads
that consistently wait on cancellation. Idle connections release response
header values and replace maps with more than 64 entries.

Run `make perf-lifecycle` to isolate the Read connection loop. A memory
transport alternates IDs 42 and 73 and checks the status and JSON for every
response. The benchmark includes parsing, admission, routing, a typed JSON
handler, cancellation and response framing. It excludes application
middleware, network calls and HTTP client allocations. Each sample uses
a single connection. Use `make perf-production` for the separate TCP test.

See [request allocation and lifetime](benchmarks/request-lifetime.md)
for the follow-up measurements, including the cost of observing `Done`.

### Lifecycle measurements

[All seven pairs](benchmarks/dea79dc-lifecycle-m2.txt) · 15 December 2026 ·
Apple M2 · darwin/arm64 · Go 1.27.5 · GOMAXPROCS=4. The baseline was
`b169976` with the same `readhttp/lifecycle_bench_test.go` as `dea79dc`.
We alternated the starting build between pairs. The isolated loop uses
300 ms Go benchmarks. Times and byte counts below are medians.

| Handler | X (ns) | XI (ns) | Time change | X → XI bytes/request |
| --- | ---: | ---: | ---: | ---: |
| JSON lookup | 1,036 | 865.5 | −16.5% | 1,040 → 976 |
| Check `Err()` | 1,045 | 874.7 | −16.3% | 1,040 → 976 |
| Poll `Done()` | 1,107 | 1,124 | +1.5% | 1,152 → 1,156 |
| Create and cancel a child | 1,363 | 1,393 | +2.2% | 1,504 → 1,508 |

The direction was consistent across all seven pairs for each handler.
Handlers polling `Done` or creating children still allocate the standard
cancellable context and pay a small extra cost for sampling. The Go
benchmark prints whole allocations per operation. See the separate
process comparison below for fractional server averages.

The same pairs included the [Read production workload](#production-http-engine).
Cold measures setup, a first verified request and teardown within an
existing process. Warm results include four clients and request monitoring.

| TCP workload | X median | XI median | X best | XI best |
| --- | ---: | ---: | ---: | ---: |
| Cold (µs) | 260.770 | 231.400 | 242.895 | 227.285 |
| Warm (requests/s) | 72,495 | 73,490 | 73,381 | 74,367 |
| Warm with cookie (requests/s) | 70,509 | 71,391 | 71,224 | 71,790 |

Read led in six of seven public warm batches and four of seven with a
cookie. Client and server together allocated 64 fewer bytes per warm
request in both cases. The network differences were much smaller than
the isolated speedup. Keep machine load and scheduling noise in mind.

### Stage XI comparison with Fiber

We ran `make perf-fiber` three times at `dea79dc` on the same Apple M2
with Go 1.27.5 and GOMAXPROCS=2. Each run used separate client and
server processes, seven rounds, 500 warmup requests and 10,000 timed
requests per batch. See the [comparison protocol](#focused-fiber-comparison).
Open any of the three raw JSON files in the local benchmark viewer.

[Run 1](benchmarks/dea79dc-fiber-m2-1.json) · [Run 2](benchmarks/dea79dc-fiber-m2-2.json) · [Run 3](benchmarks/dea79dc-fiber-m2-3.json)

Each throughput cell shows the median / peak in requests per second
across all 21 batches for that route and worker count. First response
includes connection setup and validation. Server memory measurements
use eight workers and include a small amount of control traffic.

| Route | Server | First response (µs, median) | 1 worker | 8 workers | B/req | Allocations/req |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| `/items/42` | shanraq net/http | 445.3 | 15,577 / 17,977 | 55,439 / 78,757 | 2,274.2 | 20.01 |
| `/items/42` | shanraq readhttp | 446.2 | 17,984 / 22,032 | 59,833 / 90,800 | 976.7 | 5.13 |
| `/items/42` | Fiber-v3.7.0 | 535.4 | 18,579 / 21,426 | 81,189 / 91,698 | 48.8 | 3.00 |
| `/items` | shanraq net/http | 435.6 | 14,800 / 17,854 | 61,498 / 77,260 | 2,258.0 | 19.01 |
| `/items` | shanraq readhttp | 432.3 | 17,629 / 21,385 | 72,604 / 90,918 | 952.7 | 4.13 |
| `/items` | Fiber-v3.7.0 | 543.8 | 16,657 / 19,809 | 65,454 / 88,816 | 289.1 | 3.00 |

The eight-worker medians varied across runs. Each cell below covers
seven batches. The pooled medians above use all 21 raw samples.

| Route | Server | Run 1 (req/s) | Run 2 (req/s) | Run 3 (req/s) |
| --- | --- | ---: | ---: | ---: |
| `/items/42` | shanraq net/http | 71,885 | 45,948 | 55,439 |
| `/items/42` | shanraq readhttp | 89,085 | 48,032 | 56,280 |
| `/items/42` | Fiber-v3.7.0 | 87,098 | 77,640 | 78,716 |
| `/items` | shanraq net/http | 71,580 | 45,290 | 46,458 |
| `/items` | shanraq readhttp | 88,333 | 57,007 | 65,919 |
| `/items` | Fiber-v3.7.0 | 83,025 | 48,083 | 50,838 |

At eight workers the pooled median for Read was 10.9% higher than
Fiber's on the list and 26.3% lower on the single record. Read led the
single-record test in the first run only. The first-run result did not
hold across repeats. Allocation counts were more stable. Compared with
the [stage X report](#focused-fiber-comparison), Read went from 7.00 to
5.13 allocations per lookup and from 6.00 to 4.13 per list. Fiber stayed
near 3.00 and used fewer bytes on both routes. Use the paired lifecycle
measurements above to assess the code change. These multi-server runs
compare the engines under varying machine load.

## Stage XII HTTP throughput and stability

Read validates the first request before learning a canonical public header
block. A byte-for-byte match on the same connection reuses that admission
decision for those fields. The scanner still checks each request line.
Changed headers, credentials and partial input go
through the full parser and admission checks. The standard server and
application middleware are unchanged.

When a GET response including its headers would exceed 64 KiB, Read passes
the header and body slices to `net.Buffers.WriteTo`. On direct TCP sockets,
[stage XVI](#stage-xvi-network-io-and-http-transport) also uses this path
for bodies of at least 32 KiB. This avoids copying
the entire body into a second large buffer. The handler still writes into
private storage with a 1 MiB body limit. HEAD sends only headers, and a
short or failed transfer ends the connection. Test coverage includes a
partial body write and mixed response sizes on one persistent connection.

### Compare Read revisions

Run `PERF_BASE=ca56578 make perf-stability` from a clean checkout on Linux
or macOS. Both revisions need the Read package. The command uses the same
offline build and validation protocol as [perf-pair](#compare-two-revisions)
with the Read server on both sides and 1, 8, 32 and 128 clients. The order
rotates across eight rounds. Each worker count goes first twice, once with
each build leading the pair. Each build and route has 64 fresh processes.
The last process in each round also serves the warm batches. Each client
waits for its previous response. This measures closed-loop capacity on
loopback and excludes TLS, the proxy, application middleware and storage.

The console includes minimum and maximum warm throughput, relative median
absolute deviation (MAD) and the slowest round's p99. MAD is the median
absolute distance from the median rate, divided by that median and expressed
as a percentage. A small value can hide one slow round, so inspect the
minimum and worst p99 too. Use `bin/perf/read-stability.json` for individual
rounds in their original order. The paired report has its own format.

### Three paired series on Apple M2

[Series 1](benchmarks/9286b4d-stability-m2-1.json) ·
[Series 2](benchmarks/9286b4d-stability-m2-2.json) ·
[Series 3](benchmarks/9286b4d-stability-m2-3.json).
All series used Go 1.27.5 on darwin/arm64 on 15 December 2026, with
GOMAXPROCS=2 in each process. XI is `ca56578`, XII is `9286b4d`.
The 192 cold requests per build and route had median first-response
times of 419.1 → 388.8 µs for the lookup and 406.1 → 429.4 µs for the list.

Warm throughput is the median of all 24 batches per setting in requests/s.
Wins count adjacent pairs where XII completed more requests/s. The change
compares the two pooled medians. The last two columns show the median and
maximum of XII's batch p99 latencies in microseconds.

| Route | Clients | XI | XII | Change | XII wins | XII peak | MAD % XI / XII | p99 µs | Worst p99 µs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `/items/42` | 1 | 18,234 | 18,194 | -0.2% | 7/24 | 21,668 | 2.0 / 3.4 | 101.1 | 180.6 |
| `/items/42` | 8 | 77,139 | 79,748 | +3.4% | 15/24 | 88,342 | 9.1 / 3.6 | 362.1 | 442.8 |
| `/items/42` | 32 | 61,860 | 67,999 | +9.9% | 15/24 | 92,404 | 27.8 / 19.1 | 1,525.2 | 2,420.9 |
| `/items/42` | 128 | 45,381 | 49,156 | +8.3% | 13/24 | 82,189 | 22.7 / 27.7 | 6,288.5 | 10,397.7 |
| `/items` | 1 | 17,955 | 17,959 | +0.0% | 14/24 | 21,444 | 3.1 / 2.4 | 98.7 | 131.9 |
| `/items` | 8 | 75,092 | 74,660 | -0.6% | 11/24 | 86,975 | 9.3 / 10.2 | 408.3 | 1,182.5 |
| `/items` | 32 | 50,161 | 53,387 | +6.4% | 12/24 | 92,464 | 24.3 / 26.0 | 2,030.2 | 4,848.2 |
| `/items` | 128 | 42,122 | 49,017 | +16.4% | 11/24 | 69,857 | 14.8 / 19.4 | 6,215.2 | 42,114.5 |

The eight-client lookup improved in 15 of 24 pairs and had a tighter
spread. The list was close at eight clients. At 128 clients the list
median rose 16.4% but XII led only 11 pairs and its worst p99 reached
42.1 ms. Throughput at high concurrency remains variable. Neither the
peak nor the difference of pooled medians predicts production capacity.

### Response size and production measurements

[All seven pairs](benchmarks/9286b4d-transfer-m2.txt) · Apple M2 ·
darwin/arm64 · Go 1.27.5 · GOMAXPROCS=4 · 15 December 2026.
We copied `readhttp/throughput_test.go` from `9286b4d` to a temporary
checkout of `ca56578` and alternated the build running first each round.
The tables show medians. Run `make perf-transfer` for the four fixed body
sizes. Each 500 ms sample includes one TCP client reading and checking
every byte over a persistent connection. MB/s counts payload only.
The allocation figures cover both ends, including the client HTTP parser.

| Body | XI MB/s | XII MB/s | Change | XI → XII bytes/op | XI → XII allocs/op |
| --- | ---: | ---: | ---: | ---: | ---: |
| 256 B | 9.14 | 9.21 | +0.8% | 1,372 → 1,372 | 12 → 12 |
| 32 KiB | 813.86 | 818.84 | +0.6% | 1,378 → 1,378 | 12 → 12 |
| 64 KiB | 1,189.95 | 1,310.56 | +10.1% | 75,581 → 1,380 | 21 → 12 |
| 256 KiB | 2,270.95 | 2,867.20 | +26.3% | 534,332 → 263,522 | 22 → 13 |

Both larger transfers improved in all seven pairs. The 64 KiB body fits
the retention limit on its own, but the previous combined buffer exceeded
it once headers were added. Stage XII still needed a fresh body buffer on each 256 KiB
request. [Stage XIII](#stage-xiii-high-concurrency-and-tail-latency) adds bounded reuse. The smaller sizes changed by less than 1%.

| Read measurement | XI | XII | XII faster in |
| --- | ---: | ---: | ---: |
| JSON lifecycle, no sockets (ns) | 859.0 | 792.6 | 6/7 |
| Production cold (µs) | 196.424 | 168.008 | 4/7 |
| Production warm (req/s) | 54,261 | 58,781 | 4/7 |
| Production warm with cookie (req/s) | 47,941 | 48,007 | 3/7 |

The JSON replay took 7.7% less time at the same 976 B/op. The
[production test](#production-http-engine) includes a TCP client, host
checks, request IDs and metrics. Each cold sample averaged 150 starts
with teardown. The warm runs used four clients for one second per sample.
Their sample counts and win rates leave uncertainty about small differences.

### Regression check stability

[All six local comparisons](benchmarks/9286b4d-regression-m2.json) used
`PERF_BASE=ca56578 make perf-ci` on the same M2 with GOMAXPROCS=4. The
standard HTTP server used for these workloads was unchanged. In two of
three sequential comparisons the decode p99 increased by more than the
50% limit. Even within the first reference run the decode rate moved
from 74,541 to 42,581 requests/s. The revised test alternates builds
each round and restarts both processes between rounds. All three local
repeats passed with the same threshold and request counts. Host load
was uncontrolled, so the repeats cannot isolate the effect of ordering.

### Focused comparison with Fiber

[All seven rounds](benchmarks/9286b4d-fiber-m2.json) from one
`make perf-fiber` run at `9286b4d`. The protocol is unchanged from
[Stage XI](#stage-xi-comparison-with-fiber). The table shows median first
request latency and warm throughput. The last three columns use eight
clients. Each peak is one 10,000-request batch.

| Route | Server | Cold µs | 1 client req/s | 8 clients req/s | Peak req/s | Relative MAD |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| `/items/42` | shanraq net/http | 438.6 | 14,887 | 49,045 | 78,897 | 10.1% |
| `/items/42` | shanraq readhttp | 434.9 | 18,263 | 64,245 | 88,037 | 15.6% |
| `/items/42` | Fiber v3.7.0 | 507.5 | 18,570 | 80,990 | 87,280 | 7.6% |
| `/items` | shanraq net/http | 528.9 | 14,705 | 58,723 | 76,791 | 18.2% |
| `/items` | shanraq readhttp | 474.5 | 16,810 | 56,970 | 78,796 | 29.1% |
| `/items` | Fiber v3.7.0 | 499.2 | 16,099 | 51,144 | 77,872 | 24.1% |

Read's peak exceeded Fiber's on both routes. At eight clients its median
was 20.7% lower on the lookup and 11.4% higher on the list. Read led in
three and four of seven rounds respectively. Fiber used about 3.01 server
allocations per request and Read used 5.13 and 4.13. The default Shanraq
server had the highest list median in this run. These short batches do
not establish a sustained throughput lead.

## Stage XIII high concurrency and tail latency

Read keeps up to 16 cleared body buffers with a combined idle capacity
of 4 MiB per server. The measurements below used this cache for buffers
larger than 64 KiB and up to 1 MiB. The current
[connection policy](#http1-connection-buffers) also shares medium buffers
when more than 16 connections are open. Active bodies and local buffers
are separate. If the cache lock is busy, the server skips reuse. Shutdown
drops idle buffers after draining. The engine still runs every handler.

The [optional route limit](production.md#limit-expensive-handlers) is off
in every comparison below. All measurements used Go 1.27.5 on Apple M2,
darwin/arm64, on 15 December 2026. They exclude TLS, the proxy and storage.
The client checks every response. A status or body mismatch fails the run.

### Persistent TCP transfers

Run `PERF_BASE=a17c92b make perf-tail` from the framework checkout.
The script copies the same test file into a temporary reference checkout
and alternates the leading build for eight pairs. Each worker warms one
TCP connection and sends one request at a time. Each batch covers 16,384
requests with GOMAXPROCS=4 shared by client and server. The client reads
the HTTP response and verifies the bytes within the timed operation.
There is no shared client connection pool. Each mixed batch has 15,360
responses of 128 B and 1,024 responses of 256 KiB. Transfers are staggered
across connections. The small-only control always sends 128 B.

Go calls the benchmark once with a single operation before each full
batch. The initial harness opened all worker sockets even in this probe.
After two complete trial runs a third hit a local TCP address allocation
error. We discarded that incomplete series, limited the probe to one
worker and repeated all three runs. Each full batch still uses the stated
number of connections. The table below covers only the corrected harness.
On hosts with a limited ephemeral port range, allow time between runs
for closed sockets to expire. The script publishes a new report only
after the entire series succeeds.

The [two complete trial runs](benchmarks/3aa0e4b-probes-m2.txt)
include a 56.3 ms maximum in a small-only batch at 128 clients.
They are retained for inspection and excluded from the final medians.

A second [experimental build](benchmarks/3ff157c-alternate-m2.txt) used
a smaller request layout and changed socket deadline refresh timing.
Across 24 pairs the small-only p99 at 128 clients rose 15.1% despite a
32 B/op saving. We removed both changes. In a separate
[12-pair check](benchmarks/f2e0846-control-m2.txt) with 32,768 small
responses per batch the reverted path was within 0.2% of XII on p99.
These trials informed the design and are separate from the final runs.

[Run 1](benchmarks/f2e0846-tail-m2-1.txt) ·
[Run 2](benchmarks/f2e0846-tail-m2-2.txt) ·
[Run 3](benchmarks/f2e0846-tail-m2-3.txt). The tables use all 24 pairs
per scenario. XII is `a17c92b` and XIII is `f2e0846`. We compute each
percentile inside a batch, then take the median across batches. Wins
count pairs with lower p99 for XIII. The last column shows the slowest
individual response in XIII across all three runs.

| Workload | Clients | Body | XII p99 µs | XIII p99 µs | Change | Wins | XII p99.9 µs | XIII p99.9 µs | XIII max µs |
| --- | ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Small | 8 | 128 B | 228.3 | 236.0 | +3.4% | 9/24 | 475.2 | 504.2 | 2,595 |
| Mixed | 8 | 128 B | 482.6 | 260.7 | -46.0% | 24/24 | 723.0 | 529.1 | 5,144 |
| Mixed | 8 | 256 KiB | 743.5 | 411.1 | -44.7% | 23/24 | 918.0 | 611.1 | 1,558 |
| Small | 128 | 128 B | 2,771.0 | 3,022.5 | +9.1% | 9/24 | 3,520.0 | 3,614.5 | 7,763 |
| Mixed | 128 | 128 B | 5,291.0 | 4,432.0 | -16.2% | 18/24 | 6,843.0 | 5,934.5 | 78,725 |
| Mixed | 128 | 256 KiB | 5,618.5 | 4,630.0 | -17.6% | 18/24 | 7,121.0 | 6,018.5 | 76,600 |

A 256 KiB batch percentile uses only 1,024 large transfers. Its p99.9 is
the second slowest transfer, so inspect the raw runs for outliers.
Throughput and allocated bytes per operation include the TCP client,
validation and connection teardown. Both builds use identical payloads.

| Workload | Clients | XII req/s | XIII req/s | Change | XII bytes/op | XIII bytes/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Small | 8 | 79,636 | 78,252 | -1.7% | 1,726 | 1,726 |
| Mixed | 8 | 62,145 | 70,290 | +13.1% | 18,118 | 1,830 |
| Small | 128 | 83,278 | 79,656 | -4.3% | 1,725 | 1,725 |
| Mixed | 128 | 61,887 | 62,739 | +1.4% | 18,119 | 1,847 |

At 128 clients mixed traffic allocated 89.8% fewer bytes per operation
and saw lower p99 in 18 of 24 pairs for both sizes. The slowest individual
request still took 78.7 ms. The control with small responses alone had
9.1% higher p99 at 128 clients and 3.4% higher p99 at eight clients.
That workload never borrows a large buffer. The separate control check
above did not reproduce the increase. Budget for this uncertainty when
sizing a service and test your own traffic mix.

### Where a lookup waits

Run `make perf-phases` for a diagnostic using Go's HTTP client and
`httptrace`. Each worker sends four warmup requests. Each timed batch
uses a different query index for every lookup to associate the server's
handler timestamps with the client's trace. Client and server share a
process with GOMAXPROCS=4. This diagnostic adds instrumentation overhead
and uses a different protocol from the independent comparison.

[Five samples per case](benchmarks/f2e0846-phases-m2.txt). Each cell is
the median of five batch p99 values in microseconds. The columns represent
different request distributions. Adding their percentiles would be invalid.

| Workers | Transport | Start to connection | Connection to handler | Handler | Return to first byte | First byte to validation | End to end |
| ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 8 | Shared | 69.8 | 233.3 | 10.4 | 155.8 | 156.5 | 497.5 |
| 8 | Per worker | 43.2 | 318.0 | 10.9 | 184.0 | 181.2 | 618.5 |
| 128 | Shared | 1,328 | 3,815 | 9.2 | 3,266 | 2,298 | 6,139 |
| 128 | Per worker | 64.6 | 4,853 | 7.8 | 4,082 | 2,292 | 7,957 |

At 128 clients a separate transport per worker reduced the wait for a
connection while increasing the end-to-end p99. The handler column
covers the mux and typed JSON generation. Socket I/O, parsing, framing
and scheduling contribute to the surrounding intervals. These measurements
cannot isolate kernel time or explain every outlier.

### Cold and warm JSON check

[Independent process results](benchmarks/f2e0846-stability-m2.json)
from `PERF_BASE=a17c92b make perf-stability` at `f2e0846`. The
[Stage XII protocol](#compare-read-revisions) uses GOMAXPROCS=2 per
process and a shared client transport. Each build had 64 cold starts
per route.

The table shows medians from eight warm batches of 10,000 requests.
These small JSON responses never use the large body cache.

| Route | Clients | XII req/s | XIII req/s | XII p99 µs | XIII p99 µs | XIII peak req/s |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `/items/42` | 1 | 18,081 | 18,585 | 102.9 | 101.8 | 21,507 |
| `/items/42` | 8 | 77,182 | 75,914 | 390.5 | 396.0 | 85,640 |
| `/items/42` | 32 | 67,155 | 57,178 | 1,571.1 | 1,917.4 | 90,751 |
| `/items/42` | 128 | 45,366 | 50,237 | 6,736.1 | 6,014.8 | 68,260 |
| `/items` | 1 | 17,895 | 18,040 | 103.8 | 101.1 | 21,118 |
| `/items` | 8 | 77,146 | 69,349 | 375.7 | 436.0 | 85,767 |
| `/items` | 32 | 59,067 | 47,311 | 1,836.3 | 2,262.0 | 79,108 |
| `/items` | 128 | 42,961 | 44,135 | 6,453.9 | 6,747.9 | 61,973 |

Median cold first-request latency fell from 419 to 390 µs for
`/items/42` and from 432 to 423 µs for `/items`. At 128 clients
warm p99 fell from 6.74 to 6.01 ms on the lookup and rose from
6.45 to 6.75 ms on the list. Both routes slowed at 32 clients.
Small JSON results varied with the route and concurrency. These
loopback measurements do not predict production latency.

## Stage XIV sustained load and latency profiling

Use the [soak command](../cmd/perf/soak/) to find slow windows and missed
arrivals. The [stage XIII benchmark](#stage-xiii-high-concurrency-and-tail-latency)
starts each next request as soon as the previous one completes. This test
keeps the arrival schedule fixed, even when a response takes longer.

```sh
make perf-soak
make perf-soak PERF_ARGS="-mixed -rate 20000 -workers 128 -windows 24 -out bin/perf/mixed.json"
go run ./cmd/perf/soak -report bin/perf/mixed.json
```

The last command summarizes an existing report offline. Use a different
`-out` for each series. A successful run replaces the output atomically.
By default the harness starts its own experimental Read child on a temporary IPv4
loopback port. Make sets GOMAXPROCS=2 for both processes. In this mode there is no
external target, proxy, TLS or database. Only requests for the 32 KiB
text response run the request monitor.

### Memory after a traffic burst

Use `-burst` to warm every connection with 32 KiB responses, then request
128-byte bodies on the same sockets. This exposes per-connection storage
that a steady stream of identical responses can hide. Compare with and
without a soft Go memory limit on the local server.

```sh
make perf-soak PERF_ARGS="-burst -workers 256 -windows 4 -server-procs 4 -out bin/perf/burst.json"
make perf-soak PERF_ARGS="-burst -workers 256 -windows 4 -server-procs 4 -server-memory-mib 20 -out bin/perf/pressure.json"
```

`-server-memory-mib` sets `GOMEMLIMIT` only in the local server process.
Zero inherits the environment. The generator keeps its own memory policy.
The 20 MiB setting deliberately creates pressure in this test. A soft limit
does not cap process RSS. Compare the warmup live heap with measured samples,
GC cycles, cumulative pauses, missed starts and p99 together. A smaller live
heap can also cause more frequent collections at the default GC target.

The experimental Read server trims remaining local buffers larger than 8 KiB
after 32 consecutive responses with both body length and wire buffer usage
at most 4 KiB. Larger responses restart the count. This lets alternating
workloads reuse their buffers. The check runs at response completion, so
fully idle sockets do not advance the count. The
[shared cache](#http1-connection-buffers) has separate limits.
See the [local burst measurements](benchmarks/gc-burst.md) for the live
heap, GC pauses and latency with and without a soft memory limit.

### HTTP/1 connection buffers

With up to 16 open connections, the experimental `readhttp` server can
reuse body buffers up to 64 KiB on each connection. Above 16 connections,
it shares buffers larger than 8 KiB through the same 16-slot cache used for
large responses. This takes effect as connections write responses. Opening
another socket does not scan or reclaim buffers on already idle connections.

On a cache hit, the server takes the smallest sufficient buffer up to twice
the requested capacity. A growing medium body can reserve space for headers
in the same array to avoid a second body copy. At 32 KiB, direct TCP writes
can send headers and body separately in one vector. Only complete writes
return storage to the cache, which clears it before reuse.

Run this diagnostic alone with the installed Go toolchain.

```sh
SHANRAQ_CONNECTION_BUFFERS=1 go test -v -run '^TestConnectionBuffers$' -cpu=2 -count=8 ./cmd/perf
```

The test opens 96 loopback sockets, measures the heap before any requests,
then verifies one first response and 12 warm responses per socket. It measures
the idle heap and verifies one more response on each connection. Both samples
follow a 100 ms pause and two forced garbage collections. Values are changes
in process-wide `HeapAlloc` since before dialing. They include client and
server allocations and exclude stacks and preallocated payload buffers.
First-response latency excludes the TCP handshake. Forced collections can
empty pools, so use a separate sustained-load test for service latency.

To compare two versions of `readhttp`, use the same diagnostic in both
checkouts. To test just the [Go writer patch](../contrib/go/README.md#http1-connection-buffers),
use the overlay script in one checkout.

Local memory check on 17 December 2026, Apple M2, darwin/arm64, Go 1.27.5,
`GOMAXPROCS=2`. The table shows median idle heap deltas across eight paired
runs with alternating build order. The first three rows compare the previous
and adaptive `readhttp` policies. The last three compare stock Go with the
writer overlay on the standard server. The overlay is outside Shanraq builds.

| Server | Response | Before (KiB) | After (KiB) | Change |
| --- | ---: | ---: | ---: | ---: |
| shanraq readhttp | 128 B | 1,006 | 1,007 | +0.1% |
| shanraq readhttp | 24 KiB | 5,825 | 1,084 | −81.4% |
| shanraq readhttp | 48 KiB | 5,608 | 1,217 | −78.3% |
| shanraq net/http with local Go experiment | 128 B | 1,447 | 1,066 | −26.3% |
| shanraq net/http with local Go experiment | 24 KiB | 1,333 | 939 | −29.6% |
| shanraq net/http with local Go experiment | 48 KiB | 1,329 | 939 | −29.3% |

Before the first request, the writer overlay saved about 4 KiB per socket.
The experimental server's gains came after serving medium responses. Small
responses were effectively unchanged. These figures measure retained heap
in the diagnostic. Throughput varied across runs and the writer overlay
increased warm p99 for 48 KiB responses in this series.

### Reading a soak report

- **FirstUS** measures the first verified response (128 B by default,
  32 KiB with `-text` or `-burst`, a small item record with `-json`) after TCP connect
  in a fresh server process. Each connection gets one such preflight.
  Window 0 is a five-second warmup. Both are separate from `Windows`.
- **Rate** defaults to 20,000 scheduled starts per second over 128
  persistent connections. Each client has at most one request in flight.
  Choose 1–256 workers, a rate from the worker count to 100,000 and
  1–720 five-second windows. The default 60 windows measure five minutes.
  Three rotating sample buffers let workers continue during analysis.
- **Verified** counts HTTP 200 responses of the expected length with
  matching body bytes. Small transfers are 128 B. With `-mixed`, one
  scheduled slot in each full group of 16 requests a 256 KiB body.
  With `-text`, every request returns a monitored 32 KiB string.
  With `-json`, the client alternates item IDs and checks the media type as well.
  Choose at most one of `-json`, `-text`, `-mixed` and `-burst`.
  Any I/O or validation error aborts the run. There are no retries.
- **Missed** counts starts at least 10 ms late. The client skips those
  slots and preserves future deadlines. Every window must satisfy
  `Verified + Missed = 5 × Rate`. Misses can reflect client scheduling,
  a busy connection or host contention. They are neither server
  rejections nor successful zero-latency responses.
- **Lag** measures time from scheduled start until dispatch. **RTT**
  runs from dispatch through body verification. **Total** includes
  both. Each distribution reports nearest-rank p50, p95, p99, p99.9
  (`P999`) and maximum in µs for verified transfers. Percentiles do
  not add. Check the counts before reading zeroes for empty groups.
  `WorstLagUS` includes missed slots. `MaxRTTStartUS` locates the
  slowest dispatch relative to the start of its window.
- **HeapBytes** measures server heap objects, **LiveBytes** the live
  heap at the last GC, and **AllocatedBytes** cumulative allocation
  since the previous sample. These include the server's control channel.
  `Goroutines` counts server goroutines. `SampleOffsetUS` measures
  sampling skew relative to the scheduled window end. A transfer
  belongs to its scheduled window even if it finishes in the next one.
- **GC** and **PauseUS** are changes in completed collections and total
  pause time. **WithGCEnd** counts verified RTTs containing at least one
  server GC completion. **Slow** counts RTTs of at least 2 ms and
  **SlowWithGCEnd** counts those with a completion. These associations
  use wall time across processes. Durations use monotonic time.
  Ignore associations if the clock changes or `HistoryTruncated` is true.
  A GC end timestamp cannot establish a causal link to a stall.

Keep the host idle and repeat on deployment hardware. The client also
does work, including reading each response, checking its bytes and
sorting samples. Compare windows with the same settings. Check missed
arrivals and the worst windows before drawing conclusions from medians.

### Sustained loopback measurements

We ran one series per configuration on 15 December 2026 using the same
binary from `0dfdce9` with Go 1.27.5 on Apple M2, darwin/arm64. The
series ran sequentially with 128 connections. Use `-windows 24` for the
first two runs, adding `-mixed` for the second. Use `-windows 12 -rate 60000`
for the last run. Each series used a new server process. The links
include the first request, warmup and every measured window.

| Workload | Scheduled/s | Seconds | First µs | Verified | Missed | Miss rate |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| [Small](benchmarks/0dfdce9-soak-small-m2.json) | 20,000 | 120 | 439.6 | 2,395,739 | 4,261 | 0.178% |
| [Mixed](benchmarks/0dfdce9-soak-mixed-m2.json) | 20,000 | 120 | 159.5 | 2,396,044 | 3,956 | 0.165% |
| [Small, high rate](benchmarks/0dfdce9-soak-pressure-m2.json) | 60,000 | 60 | 165.6 | 3,586,751 | 13,249 | 0.368% |

Latency values are in µs. The first four columns of measurements are
medians of five-second percentiles. The last two show the worst window
p99 from scheduled start and the longest individual round trip.

| Workload | Lag p99 | RTT p99 | Total p99 | Total p99.9 | Worst total p99 | Max RTT |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Small | 48.0 | 130.4 | 163.7 | 7,894.1 | 7,363.8 | 42,853.3 |
| Mixed | 73.3 | 128.2 | 161.5 | 6,612.5 | 5,758.8 | 51,552.2 |
| Small, high rate | 73.9 | 561.1 | 613.3 | 3,894.5 | 11,799.2 | 48,514.2 |

Heap ranges use the end-of-window samples. Counts and pause time cover
all measured windows. The final column counts slow requests that
included at least one server GC completion.

| Workload | Live MiB | Heap MiB | GC cycles | Pause ms | RTT ≥2 ms | With GC end |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Small | 1.429–1.434 | 1.552–3.658 | 606 | 30.12 | 5,472 | 185 |
| Mixed | 1.939–2.199 | 2.439–4.383 | 616 | 27.22 | 4,300 | 219 |
| Small, high rate | 1.436–1.447 | 1.478–3.225 | 909 | 44.98 | 16,383 | 1,024 |

At 20,000 scheduled starts per second, millisecond spikes were easy to
miss in the median. In small-only window 16, total p99 reached 7.36 ms.
In mixed window 9 it reached 5.76 ms, with 1,146 missed starts. Across
the mixed run, 149,767 large responses passed validation. Median RTT p99
was 109 µs for small transfers and 229 µs for large transfers.

In the first two runs, 404 of 9,772 round trips taking at least 2 ms
contained a server GC completion. Neither run's longest RTT contained
one. Most of these delays remain unexplained. Longer transfers also
have more opportunity to overlap a GC. Investigate host scheduling,
client timer lag and socket delays before changing the server GC policy.

At 60,000 scheduled starts per second, window 7 had 5,972 missed starts
and the worst total p99 of 11.80 ms. Lag p99 reached 8.90 ms and RTT p99
reached 3.24 ms. The generator was late even before dispatch. These
numbers cannot establish the server's maximum throughput.

All 60 measured samples showed 130 server goroutines. The live heap
stayed below 2.20 MiB at those sample points. One or two minutes per
configuration are too short to rule out slow leaks. For a longer check,
run `make perf-soak PERF_ARGS="-windows 720"` on a dedicated host.

## Stage XV runtime scheduling and latency reduction

At fixed arrival rates, analyzing a completed window competes with the
workers starting the next one. Use `make perf-soak` to record timing
and [scheduler samples](observability.md#scheduler-delays) in both
processes. Existing stage XIV reports still work with `-report`. They
have no scheduler counters.

- `ClientScheduler` and `ServerScheduler` measure sampled runnable waits
  between snapshots. Compare `AtLeast1ms` to `Samples` on the same side.
  `P99FloorUS` and `P999FloorUS` are lower bucket edges. The client and
  server take separate snapshots near each window boundary.
- `AnalysisUS` times the client's statistics calculation after this
  window, including any time descheduled. The next window is already
  queued. The final calculation runs after the last transfer.
- `BoundaryMissed` counts missed starts among `BoundarySlots` scheduled
  in the first 100 ms of each five-second window. That is 2% of all
  slots at the rates tested. The first measured window follows warmup.
  A miss still counts in `Missed` and never enters verified latencies.

### Reducing measurement overhead

The generator now reuses one scratch slice across the three rotating
buffers. For at least 8,192 observations it counts durations by their
leading bits and sorts only the groups containing the requested ranks.
The returned values are original nanosecond measurements. No bucket
midpoint replaces an HTTP latency. The collector yields periodically
during long scans and visits server GC completions in schedule order
while checking each actual dispatch time.

The [tests](../cmd/perf/soak/quantiles_test.go) compare all ranks with a
full sort on inputs up to 500,000 values, including ties, long tails and
single-bucket inputs. They also check that the two body-size partitions
still contain every sample for the combined distribution.

```sh
go test -run '^$' -bench '^BenchmarkWindowAnalysis$' -cpu 2 -benchtime=300ms -count=5 ./cmd/perf/soak
```

On Apple M2 with Go 1.27.5, darwin/arm64, on 15 December 2026, the
median time for a synthetic window of 300,000 records and 75 GC events
fell from 86.05 to 8.10 ms. [Both sets of five samples](benchmarks/d575c20-analysis-m2.txt)
use the same benchmark file from `d575c20`. The optimized microbenchmark
amortizes one scratch allocation over the loop. Live runs allocate that
buffer before timing. This is a measurement of analysis cost alone.

### Scheduled traffic

The control (`5bbc1a2`) adds scheduler measurements to stage XIV.
The candidate (`d575c20`) changes the collector. Both used the same
Read server, the same 10 ms miss threshold and GOMAXPROCS=2 in each
process. Run the following command in each checkout, saving a separate
output for each run.

```sh
make perf-soak PERF_ARGS="-rate 60000 -workers 128 -windows 5 -out bin/perf/run1.json"
```

Each run launched a fresh server, verified the first request, warmed
up for five seconds and measured five more five-second windows.
The first control was the initial diagnostic, before implementation.
The remaining seven runs followed in candidate, candidate, control,
control, candidate, candidate, control order. We retained all eight.
The tables exclude first requests and warmups. Percentiles are medians
of per-window percentiles. Times in the tables are in milliseconds.

| Run | Analysis | Total p99 | Total p99.9 | RTT p99 | RTT p99.9 | Missed in first 100 ms | All missed |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Control [1](benchmarks/5bbc1a2-schedule-control1-m2.json) · [2](benchmarks/5bbc1a2-schedule-control2-m2.json) · [3](benchmarks/5bbc1a2-schedule-control3-m2.json) · [4](benchmarks/5bbc1a2-schedule-control4-m2.json) | 88.73 | 0.973 | 5.767 | 0.798 | 2.422 | 2,388 | 24,892 |
| Optimized [1](benchmarks/d575c20-schedule-opt1-m2.json) · [2](benchmarks/d575c20-schedule-opt2-m2.json) · [3](benchmarks/d575c20-schedule-opt3-m2.json) · [4](benchmarks/d575c20-schedule-opt4-m2.json) | 10.03 | 0.303 | 0.871 | 0.276 | 0.825 | 0 | 66,905 |

| Run | Client samples ≥1 ms / all | Server samples ≥1 ms / all | Worst total p99 | Max RTT |
| --- | ---: | ---: | ---: | ---: |
| Control | 664 / 1,491,370 | 508 / 763,386 | 11.106 | 96.680 |
| Optimized | 2,090 / 1,472,569 | 1,730 / 757,738 | 17.714 | 96.752 |

Each build had 6,000,000 scheduled starts, including 120,000 in the
boundary periods. The optimized collector cut median analysis time by
88.7% and had no boundary misses in this sample. Its run-level median
total p99 was lower in three of four pairs. Its overall miss rate,
however, rose from 0.415% to 1.115%. Optimized run 4 alone missed
43,417 starts, including 33,418 in its last window. That window had
1,496 client and 1,159 server scheduler samples of at least 1 ms.
The slowest RTT remained about 97 ms.

The measurements support faster analysis. They do not establish a
production HTTP speedup. Late starts are omitted from latency
percentiles, the host was shared and both processes experienced stalls.
Use the miss rate and worst windows alongside median latency.

### Comparing execution budgets

Run `make perf-scheduler` for two pairs with server GOMAXPROCS in
the order 1, 2, 2, 1. The client stays at 2. Each process starts fresh
and each run has a warmup followed by three measured windows at
60,000 scheduled small responses per second over 128 connections.
The command prints the new output directory. Review an individual
file with `go run ./cmd/perf/soak -report path/to/single1.json`.

For a custom experiment, use
`make perf-soak PERF_ARGS="-server-procs 4 -rate 20000 -mixed"`.
Zero or omission inherits the client environment. Only the child receives
the override. No framework package sets the application's GOMAXPROCS.

The following local runs used `36af7f1` with the same environment and
units as above. This revision exposes the scheduler sampler in
`observe` and serializes calls on a shared probe.

| Run | Analysis | Total p99 | Total p99.9 | RTT p99 | RTT p99.9 | Missed in first 100 ms | All missed |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| One slot [1](benchmarks/36af7f1-schedule-single1-m2.json) · [2](benchmarks/36af7f1-schedule-single2-m2.json) | 7.89 | 5.497 | 10.943 | 1.618 | 2.708 | 1,986 | 42,144 |
| Two slots [1](benchmarks/36af7f1-schedule-dual1-m2.json) · [2](benchmarks/36af7f1-schedule-dual2-m2.json) | 8.78 | 3.475 | 15.777 | 0.935 | 8.193 | 0 | 15,898 |

| Run | Client samples ≥1 ms / all | Server samples ≥1 ms / all | Worst total p99 | Max RTT |
| --- | ---: | ---: | ---: | ---: |
| One slot | 113 / 430,887 | 615 / 223,622 | 15.816 | 90.182 |
| Two slots | 516 / 443,392 | 411 / 227,895 | 12.482 | 42.495 |

With two server slots the median scheduled p99 and the miss count
were lower, but p99.9 was higher. One slot missed 41,064 starts in
its first run and 1,080 in its second. The variation within a setting
is too large to recommend a universal limit. Keep the Go runtime
default and repeat on the target hardware with its real CPU quota.
Compare client and server scheduler samples with misses before tuning.

## Stage XVI network I/O and HTTP transport

The experimental Read server still runs behind a trusted local proxy.
`shanraq.Run` continues to use the standard HTTP server. The largest gains
in these tests came from avoiding unnecessary copies in two paths.

- **Strings.** Use `io.WriteString(w, text)` when the handler already has
  a string. The request monitor forwards the call and Read copies the
  string directly into its own response buffer.
- **HEAD.** The handler still runs. Read counts every accepted byte against
  the 1 MiB limit and uses the full length for framing. Content detection
  needs at most the first 512 bytes. An explicit content type lets Read
  discard the entire body as the handler writes it.
- **TCP.** For GET bodies of at least 32 KiB on a direct `*net.TCPConn`,
  Read passes separate header and body slices to `net.Buffers.WriteTo`.
  Wrapped connections keep the original 64 KiB combined size threshold.
  Smaller responses use a single joined write. The number of kernel calls
  depends on the socket and operating system.

An [8 KiB threshold trial](benchmarks/b1c93f6-transport-trial-m2.txt)
lost all four throughput pairs on 8 KiB GETs. Median throughput fell
6.7% and p99 rose 9.9%. The trial used the lower threshold on wrappers
too and allocated an unused HEAD client buffer. It is excluded from
the final comparison.

### Persistent TCP comparison

```sh
PERF_BASE=dcdc57e make perf-transport
```

Run on 15 December 2026 with Go 1.27.5 on Apple M2, darwin/arm64.
The reference `dcdc57e` adds the benchmark to the stage XV server.
The candidate is `b1c93f6`. With no explicit reference, the script uses
`HEAD^`. Each invocation alternates build order over eight pairs and
writes `bin/perf/transport.txt`. Save it before running the next series.

Both sides use the same benchmark, eight persistent IPv4 loopback
connections and four Go execution slots shared by client and server.
Each connection completes one warmup request. Timed batches verify
4,096 responses per case, checking status, content length and GET
payloads. HEAD sends headers for a 1 MiB representation. Only Text
runs through `observe.Measure`. No TLS, proxy or database participates.

The tables give medians across 24 batches per build from
[series 1](benchmarks/b1c93f6-transport-m2-1.txt),
[series 2](benchmarks/b1c93f6-transport-m2-2.txt) and
[series 3](benchmarks/b1c93f6-transport-m2-3.txt).
Wins count faster candidate batches within pairs. Peak is the highest
single candidate rate. B/op includes both client and server. Each
latency percentile uses nearest rank within a batch.

| Workload | Before req/s | After req/s | Change | Wins | Peak after | Before B/op | After B/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| GET 256 B | 99,242 | 97,474 | -1.8% | 6/24 | 122,318 | 1,727 | 1,726 |
| GET 8 KiB | 100,954 | 100,470 | -0.5% | 15/24 | 116,196 | 1,726 | 1,726 |
| GET 32 KiB | 86,243 | 85,772 | -0.5% | 15/24 | 100,733 | 1,728 | 1,728 |
| GET 60 KiB | 63,780 | 64,868 | +1.7% | 17/24 | 88,122 | 1,728 | 1,728 |
| GET 256 KiB | 20,634 | 20,274 | -1.7% | 18/24 | 37,117 | 4,224 | 3,840 |
| Text 32 KiB | 40,120 | 59,216 | +47.6% | 24/24 | 99,278 | 34,510 | 1,728 |
| HEAD 1 MiB | 36,068 | 80,742 | +123.9% | 24/24 | 124,906 | 24,667 | 1,627 |

| Workload | Before p99 µs | After p99 µs | Change | Before p99.9 µs | After p99.9 µs |
| --- | ---: | ---: | ---: | ---: | ---: |
| GET 256 B | 169.4 | 185.6 | +9.6% | 358.1 | 416.6 |
| GET 8 KiB | 171.3 | 175.7 | +2.6% | 355.4 | 359.6 |
| GET 32 KiB | 208.5 | 204.4 | -1.9% | 453.8 | 406.8 |
| GET 60 KiB | 261.2 | 261.9 | +0.2% | 481.9 | 505.1 |
| GET 256 KiB | 878.1 | 904.9 | +3.0% | 1,172.5 | 1,209.5 |
| Text 32 KiB | 732.5 | 332.0 | -54.7% | 902.8 | 690.2 |
| HEAD 1 MiB | 595.0 | 201.6 | -66.1% | 911.0 | 250.6 |

Text and HEAD improved in every throughput pair. The byte-slice GET
results vary by size. In a [longer 256 B check](benchmarks/b1c93f6-transport-256-m2.txt)
with 12 alternating pairs of 32,768 operations, median throughput moved
from 96,048 to 96,906 req/s (+0.9%) and p99 from 198.1 to 185.2 µs
(−6.5%). The short-batch decline did not repeat. Treat small GET
differences as inconclusive. To run one long batch on either revision,
use `go test ./readhttp -run '^$' -bench '^BenchmarkHTTPTransport$/^GET-256$' -benchtime=32768x -benchmem -cpu=4`.

### Monitored text at a fixed arrival rate

```sh
make perf-soak PERF_ARGS="-text -workers 128 -rate 20000 -windows 4"
make perf-soak PERF_ARGS="-text -workers 128 -rate 20000 -windows 12"
```

Save each JSON report before the next run. Both processes use
`GOMAXPROCS=2`. First measures the first response after connecting.
Five seconds of warmup precede the measured windows. Runs 1 and 2
used before/after then after/before order. Runs 3 and 4 reversed that
order. The reference binary was built from a Git archive of `dcdc57e`,
so its JSON revision field is empty.

Total includes client scheduling delay. RTT starts at dispatch. The
p99 and p99.9 columns give medians of five-second window percentiles.
Missed starts were at least 10 ms late and never sent. Server B/op
divides the change in allocated bytes, including sampling overhead,
by the verified count. GC cycles are totals. Some reference windows
exceeded the GC timestamp history, so avoid attributing individual
delays to GC from those reports.

| Build | Time | First µs | Verified | Missed | Total p99 µs | Total p99.9 µs | RTT p99 µs | Server B/op | GC cycles |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [Before 1](benchmarks/dcdc57e-text-m2-1.json) | 20 s | 436.4 | 398,464 | 1,536 | 364.8 | 11,501.9 | 334.4 | 33,366 | 1,288 |
| [After 1](benchmarks/b1c93f6-text-m2-1.json) | 20 s | 524.6 | 398,725 | 1,275 | 130.7 | 15,106.3 | 105.4 | 597 | 44 |
| [Before 2](benchmarks/dcdc57e-text-m2-2.json) | 20 s | 2535.8 | 398,902 | 1,098 | 270.1 | 5,507.5 | 241.0 | 33,366 | 1,296 |
| [After 2](benchmarks/b1c93f6-text-m2-2.json) | 20 s | 186.7 | 398,809 | 1,191 | 225.0 | 9,752.5 | 183.6 | 597 | 44 |
| [Before 3](benchmarks/dcdc57e-text-m2-3.json) | 60 s | 1726.0 | 1,195,145 | 4,855 | 347.4 | 17,547.6 | 310.7 | 33,367 | 3,845 |
| [After 3](benchmarks/b1c93f6-text-m2-3.json) | 60 s | 1376.2 | 1,198,306 | 1,694 | 124.8 | 208.9 | 100.6 | 597 | 131 |
| [Before 4](benchmarks/dcdc57e-text-m2-4.json) | 60 s | 229.8 | 1,189,794 | 10,206 | 390.1 | 11,459.4 | 356.9 | 33,367 | 3,858 |
| [After 4](benchmarks/b1c93f6-text-m2-4.json) | 60 s | 1655.3 | 1,197,055 | 2,945 | 120.7 | 204.4 | 96.5 | 597 | 131 |

Server allocations fell by about 98% in every pair. In the two
minute-long runs per build, missed starts fell from 15,061 to 4,639
out of 2.4 million scheduled per build. A single five-second window
accounted for 6,423 misses in Before 4. Scheduled p99 improved in
all four pairs. Scheduled p99.9 increased in both short comparisons
and decreased in both longer comparisons. First-response times also
varied. Repeat on the target host with a separate load generator
before predicting production latency.

## Stage XVII small responses and tail latency

The experimental `readhttp.Server` now sizes storage for repeated public header blocks
by field count. A Host-only request needs no value slots. One or two
optional fields use two slots, and three or four use four. Each request
still owns its URL, headers and mutable slices. Escaped paths keep the
standard URL parser. Private or changed headers still use the full
request parser.

The response writer reserves 256 bytes on its first write and reuses
the HTTP 200 status line and automatic Date header on the same connection
within one second. Other statuses supply their own line. The handler can
still set or suppress Date. No payload, request ID or application header
is cached by this change. The standard HTTP server remains the default.

### Reproduce the short response tests

```sh
PERF_BASE=a14e577 make perf-small
make perf-soak PERF_ARGS="-json -rate 30000 -workers 128 -windows 6"
go run ./cmd/perf/soak -report bin/perf/soak.json
```

Save the reports under distinct names between runs. The reference
`a14e577` adds the harness to stage XVI. The candidate is `cbdc3c2`.
Measurements were taken on 15 December 2026 on Apple M2, darwin/arm64
with Go 1.27.5. Both processes ran on the same host for scheduled
traffic. No proxy, TLS or database was involved.

### Paired comparisons

Each invocation of `make perf-small` alternates the build order over
eight pairs of 32,768 operations per workload. By default the reference
is the first parent of HEAD. The same benchmark code runs on both builds
with four Go execution slots.

- JSON drives a parameterized route through the connection loop in
  memory. The test checks two alternating IDs. Its ns/op includes
  parsing, routing, encoding and framing without network I/O.
- GET-256 uses eight persistent TCP connections and a 256-byte body.
  Each connection completes one warmup request. Workers verify every
  payload before recording latency. B/op includes client and server.

Values are medians of the individual batch metrics across
[run 1](benchmarks/cbdc3c2-small-m2-1.txt),
[run 2](benchmarks/cbdc3c2-small-m2-2.txt) and
[run 3](benchmarks/cbdc3c2-small-m2-3.txt). A better pair means a
higher request rate or a lower cost or latency. Ties are excluded
from the win count. The maximum latency row summarizes batch maxima.

| Workload | Metric | Before | After | Change | Better pairs |
| --- | --- | ---: | ---: | ---: | ---: |
| JSON | ns/op | 826.15 | 794.1 | -3.9% | 24/24 |
| JSON | B/op | 976 | 944 | -3.3% | 24/24 |
| JSON | allocs/op | 5 | 5 | +0.0% | 0/24 |
| GET-256 | ns/op | 8,162.5 | 8,178.5 | +0.2% | 7/24 |
| GET-256 | req/s | 122,511 | 122,268.5 | -0.2% | 7/24 |
| GET-256 | maximum (µs) | 461.4 | 438.7 | -4.9% | 16/24 |
| GET-256 | p99 (µs) | 144.6 | 143.65 | -0.7% | 14/24 |
| GET-256 | p99.9 (µs) | 317.85 | 315.9 | -0.6% | 11/24 |
| GET-256 | B/op | 1,726 | 1,694 | -1.9% | 24/24 |
| GET-256 | allocs/op | 14 | 14 | +0.0% | 0/24 |

Peak throughput reached 123,891 req/s before and 123,550 req/s after.

JSON used 32 fewer bytes per request and ran faster in all 24 pairs.
Allocation counts stayed flat. The TCP test also saved 32 B/op, but
throughput fell slightly and the tail latency wins were inconsistent.
These measurements do not establish a transport speedup.

### Scheduled JSON transfers

The client schedules 30,000 starts per second over 128 persistent
connections and verifies the status, media type, length and bytes
returned by `shanraq.JSON` for `/items/42` and `/items/73`. The two
responses differ in both content and length. Client and server each
use two Go execution slots. First measures the first response after
TCP connection setup in a fresh process. The five-second warmup is
separate. Each percentile is the median of six five-second window
percentiles. Total includes client scheduling delay. RTT starts when
the request is dispatched. Missed starts are omitted from latency
samples. Server B/op includes sampling overhead.

| Build | First µs | Verified | Missed | Total p99 µs | Total p99.9 µs | RTT p99 µs | RTT p99.9 µs | Server B/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [Before 1](benchmarks/a14e577-small-json-m2-1.json) | 375.8 | 897,836 | 2,164 | 230.7 | 9,534.0 | 193.4 | 5,993.2 | 976 |
| [After 1](benchmarks/cbdc3c2-small-json-m2-1.json) | 488.6 | 899,097 | 903 | 116.0 | 278.8 | 93.1 | 256.5 | 944 |
| [After 2](benchmarks/cbdc3c2-small-json-m2-2.json) | 141.7 | 899,414 | 586 | 119.6 | 292.9 | 95.8 | 270.9 | 944 |
| [Before 2](benchmarks/a14e577-small-json-m2-2.json) | 801.6 | 898,818 | 1,182 | 116.5 | 290.7 | 92.4 | 268.3 | 976 |

The table follows execution order. The first reference run preceded
the code changes. The second pair reversed the order. Total p99 fell
in the first pair but rose from 116.5 to 119.6 µs in the second.
The large first-run p99.9 difference did not repeat either. Across
1,800,000 scheduled starts per build, the client missed 3,346 starts
before (0.186%) and 1,489 after (0.083%). Host scheduling affects
both processes. Use separate hosts for a production latency claim.

## Stage XVIII Linux network and production benchmarking

Run `make perf-network` with Go, Bash and OpenSSL 3 for a local smoke
test. This is also the Linux CI check. It starts fresh processes for
each backend, generates a one-day test certificate, verifies the JSON
responses, replays the reports and deletes the temporary keys. CI
archives six loopback reports. Timing on a shared runner is
diagnostic and does not gate releases.

### Two private hosts

Build `go build -o soak ./cmd/perf/soak` at the same revision on each
machine. Use an isolated test network. The benchmark accepts literal
private or loopback IPv4 addresses only. The proxy admits a single source
IP. Restrict ingress to that generator at the network boundary as well.
The sample endpoint returns runtime and build information. Use a fresh
certificate dedicated to this test. Never reuse a production key.

On the server, substitute your own addresses for the example pair.

```sh
umask 077
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 \
  -subj /CN=shanraq-soak.test -addext subjectAltName=DNS:shanraq-soak.test \
  -keyout key.pem -out cert.pem
GOMAXPROCS=2 ./soak edge -listen 10.44.0.1:9443 -peer 10.44.0.2 \
  -cert cert.pem -key key.pem -backend standard -ttl 10m
```

Copy only the public `cert.pem` to the generator over a trusted channel.
The client uses this trust pool and verifies the fixed test name. No
DNS lookup, system proxy or application credentials are required.

```sh
GOMAXPROCS=2 ./soak -connect 10.44.0.1:9443 -cert cert.pem \
  -json -workers 64 -rate 8000 -windows 3 -out standard-1.json
./soak -report standard-1.json
```

Stop the edge with SIGTERM or let its lifetime expire. Restart with
`-backend read` and save a different report. Use `-unpooled` on the
edge to run the proxy control. Alternate the order and keep the same
client settings. Allow enough time for connection setup, five seconds
of warmup and five seconds per measured window. For longer series,
increase `-ttl` up to two hours. Remove the temporary key after testing.

### What crosses the network

By default the generator sends HTTP/1.1 over TLS 1.3 to a Go reverse proxy.
It forwards requests to a fixed loopback listener running either
`net/http.Server` or `readhttp.Server`. Both use `shanraq.Handler` in
production mode with the same host allowlist, security headers and
request monitoring. The Read server remains loopback-only. The default
proxy retains up to 64 idle 32 KiB copy buffers. This optimization
belongs to the test proxy and does not change application defaults.

- **ConnectUS** includes the first TCP connection and TLS handshake.
  New TLS reports split those phases into **TCPUS** and **TLSUS**.
  **FirstUS** starts after that handshake and ends after body validation.
  Each data socket completes one preflight before the warmup.
- **Verified per scheduled second** divides successful responses by
  the scheduled measurement duration. Late starts skipped at 10 ms
  count as misses. The generator never retries a failed verification.
- **Total** includes client scheduling delay. **RTT** measures the
  HTTP exchange through response verification. Both use the client's
  monotonic clock. GC overlap and server clock offsets are unavailable
  across machines. Ignore those zero fields in reports with `Edge`.
- The proxy and backend share a process. Heap, GC and allocation
  counters include both, plus a separate HTTPS sampling request per
  boundary. Sampling can straddle window boundaries. Linux TCP counters
  cover the entire server network namespace, including loopback. Missing
  or reset counters are omitted. RetransSegs alone cannot identify a
  network bottleneck.

### Linux arm64 measurements

On 15 December 2026, two Alpine Linux guests (6.12.115-0-virt) ran
`b7f1ae2` built with Go 1.27.5, CGO disabled, `-trimpath -ldflags="-s -w"`.
Each had two vCPUs, 512 MiB of RAM and GOMAXPROCS=2. The guests shared
one Apple M2 host and used a private virtio link with MTU 1500. There
was no public network traffic, database or live site in this test.

Every row used a new edge process and generator, 64 persistent HTTPS
connections and alternating item JSON responses. Each table starts
with a fresh pair of VMs. The first connection includes any guest
startup effects. Warmup and preflight are excluded from window counts.
Percentiles are medians of the five-second window percentiles. B/op
divides the total server allocation delta by verified responses.
`shanraq net/http` and `shanraq readhttp` use the same pooled proxy. Control uses `shanraq readhttp` with
proxy buffer reuse disabled.

**8,000 scheduled starts/s**, three measured windows per run.

| Run | Backend | Connect ms | First ms | Verified | Missed | p99 ms | p99.9 ms | RTT p99 ms | B/op | GC | RetransSegs |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [1](benchmarks/b7f1ae2-linux-tls-arm64-1.json) | shanraq net/http | 1,698.927 | 1.549 | 120,000 | 0 | 1.180 | 2.084 | 0.923 | 12,107 | 467 | 0 |
| [2](benchmarks/b7f1ae2-linux-tls-arm64-2.json) | shanraq readhttp | 7.968 | 1.373 | 119,183 | 817 | 1.557 | 22.873 | 1.289 | 10,789 | 371 | 0 |
| [3](benchmarks/b7f1ae2-linux-tls-arm64-3.json) | Control | 7.815 | 1.281 | 119,738 | 262 | 1.962 | 20.835 | 1.543 | 43,604 | 1,626 | 0 |
| [4](benchmarks/b7f1ae2-linux-tls-arm64-4.json) | Control | 4.343 | 0.583 | 119,539 | 461 | 2.237 | 24.053 | 1.801 | 43,607 | 1,582 | 0 |
| [5](benchmarks/b7f1ae2-linux-tls-arm64-5.json) | shanraq readhttp | 6.828 | 0.958 | 119,643 | 357 | 1.239 | 21.184 | 1.028 | 10,785 | 379 | 0 |
| [6](benchmarks/b7f1ae2-linux-tls-arm64-6.json) | shanraq net/http | 3.843 | 0.741 | 119,774 | 226 | 1.096 | 2.239 | 0.869 | 12,106 | 406 | 0 |

**16,000 scheduled starts/s**, two measured windows per run.

| Run | Backend | Connect ms | First ms | Verified | Missed | p99 ms | p99.9 ms | RTT p99 ms | B/op | GC | RetransSegs |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [1](benchmarks/b7f1ae2-linux-tls-arm64-fast-1.json) | shanraq readhttp | 1,705.776 | 1.798 | 159,344 | 656 | 8.938 | 12.899 | 5.301 | 10,816 | 411 | 0 |
| [2](benchmarks/b7f1ae2-linux-tls-arm64-fast-2.json) | shanraq net/http | 8.518 | 1.546 | 159,065 | 935 | 5.718 | 18.070 | 3.548 | 12,136 | 436 | 0 |
| [3](benchmarks/b7f1ae2-linux-tls-arm64-fast-3.json) | shanraq net/http | 8.313 | 1.389 | 158,881 | 1,119 | 12.939 | 17.179 | 6.517 | 12,141 | 393 | 0 |
| [4](benchmarks/b7f1ae2-linux-tls-arm64-fast-4.json) | shanraq readhttp | 6.577 | 1.213 | 158,830 | 1,170 | 6.032 | 22.613 | 3.425 | 10,810 | 435 | 0 |

At 8,000 starts/s, buffer reuse reduced combined allocated bytes per
verified response from 43,605 to 10,787 for Read. GC cycles fell from
3,208 to 750 across the two runs in each configuration. Missed starts
increased from 723 to 1,174. Standard with pooling missed 226 and had
the lowest scheduled p99 in both comparisons.

At 16,000 starts/s, Read verified 318,174 requests in 20 scheduled
seconds (15,908.7/s). Standard verified 317,946 (15,897.3/s).
Across the four measured windows per backend, median scheduled p99
was 6.475 ms for Read and 10.044 ms for Standard. The p99 winner
changed with the run order. Median p99.9 was close at 17.215 and
17.179 ms respectively. The first connection after each guest boot
took about 1.7 seconds with either backend. Subsequent connections
to fresh processes took under 9 ms.

The results support using a bounded proxy buffer pool for allocation
savings. They do not establish a consistently faster backend or a
maximum throughput. Repeat on independent hardware with longer windows
of observation before choosing an engine for a deployment.

### Cold connection investigation

Revision `aa6a0d7` added individual dial and handshake timers.
On a fresh guest pair, the pooled Read edge stayed running across
two generator processes. Each ran with `-json -workers 8 -rate 1000
-windows 1`. Neither generator used TLS session resumption.

| Generator | TCP dial ms | TLS handshake ms | First HTTP response ms | Verified | Missed |
| --- | ---: | ---: | ---: | ---: | ---: |
| [First after boot](benchmarks/aa6a0d7-cold-linux-arm64-1.json) | 1.439 | 1,702.820 | 1.817 | 5,000 | 0 |
| [Second process](benchmarks/aa6a0d7-cold-linux-arm64-2.json) | 0.172 | 3.351 | 0.286 | 5,000 | 0 |

The outlier occurred during the handshake, before the first HTTP
request. The measurements cannot identify its root cause or predict
how often it occurs on a long-running host. Keep cold handshake time
separate from steady-state request latency.

## Stage XIX TLS and connection reuse

### Reproducing the cold handshake

The first TLS delay from stage XVIII came from waiting for the Linux
random number generator in these minimal guests. We repeated the cold
test on the unchanged `7844fa8` binary with fresh VMs each time.
Both guests had a virtual entropy device. The earlier initramfs loaded
the network modules and left the device driver unloaded. We varied
only which guest loaded `rng-core` and `virtio-rng` before networking.

The server started about three seconds after boot and the generator
about five seconds after boot. Each run used the pooled Read edge,
eight HTTPS connections, 1,000 scheduled JSON requests/s and one
measured five-second window. The two ready columns refer to the
kernel's `random: crng init done` event in seconds since each guest
boot. See the [guest measurements](benchmarks/7844fa8-rng-linux.txt).

| Run | RNG driver | Client ready (s) | Server ready (s) | TCP (ms) | TLS (ms) | First response (ms) |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| [1](benchmarks/7844fa8-rng-linux-1.json) | Neither | 5.990 | 6.846 | 1.432 | 1738.432 | 1.903 |
| [2](benchmarks/7844fa8-rng-linux-2.json) | Both | 0.100 | 0.100 | 1.917 | 6.894 | 2.611 |
| [3](benchmarks/7844fa8-rng-linux-3.json) | Server only | 5.951 | 0.102 | 1.760 | 843.240 | 1.743 |
| [4](benchmarks/7844fa8-rng-linux-4.json) | Client only | 0.100 | 5.970 | 1.887 | 845.772 | 1.679 |
| [5](benchmarks/7844fa8-rng-linux-5.json) | Both | 0.101 | 0.101 | 1.329 | 6.637 | 2.688 |
| [6](benchmarks/7844fa8-rng-linux-6.json) | Neither | 5.958 | 6.846 | 2.274 | 1732.397 | 1.849 |

The delay returned on the last boot with neither driver loaded.
Loading the driver on both guests reduced the first handshake from
1.73–1.74 s to 6.6–6.9 ms. These numbers describe this VM boot path.
They do not predict a similar change for an already running host.
No TLS settings, certificate checks or random sources in Go changed
between these six runs.

### Measuring connection reuse

Follow the [private host setup](#two-private-hosts) with a fresh
certificate, the same binary on both machines and entropy available
before launch. The server uses HTTP keep-alive to the application by
default. Pass `-no-reuse` to `soak edge` for a control that closes
the upstream connection after every request. The external HTTPS
connections stay open in both cases.

```sh
GOMAXPROCS=2 ./soak edge -listen 10.44.0.1:9443 -peer 10.44.0.2 \
  -cert cert.pem -key key.pem -backend read -ttl 2m
```

On the generator, compare the following with a second invocation
without `-resume`. Use different output names and restart the edge
between runs.

```sh
GOMAXPROCS=2 ./soak -connect 10.44.0.1:9443 -cert cert.pem -resume \
  -json -workers 64 -rate 1500 -windows 2 -out resumed.json
./soak -report resumed.json
```

The first connection always starts with an empty cache. With
`-resume`, subsequent workers can use a session ticket from a previous
preflight. The cache is private to that generator run. The sampling
connection has its own TLS configuration. The report separates full
and resumed handshakes using the negotiated result. Each group
excludes the first connection and is meaningful only with a positive
count. TLS handshakes finish before the steady traffic windows.

### Private network results

Revision `ea3a0de` ran on the same Linux VM configuration with
`virtio-rng` loaded on both guests. Each row used a fresh generator
and pooled Read edge. All 63 subsequent connections negotiated the
indicated handshake type. Dials count new proxy-to-application TCP
connections between server samples during the measured windows.
Sampling at a boundary can include adjacent requests. RTT p99 is the
median of the two window percentiles. Server B/op includes the proxy,
application and runtime sampling.

| Run | TLS after first | TLS p50 (µs) | Upstream | Dials | Verified | Missed | RTT p99 (µs) | Server B/op |
| --- | --- | ---: | --- | ---: | ---: | ---: | ---: | ---: |
| [1](benchmarks/ea3a0de-reuse-linux-1.json) | Full | 1,126.3 | keep-alive | 0 | 14,963 | 37 | 798.0 | 10,772 |
| [2](benchmarks/ea3a0de-reuse-linux-2.json) | Resumed | 1,040.7 | keep-alive | 1 | 15,000 | 0 | 751.9 | 10,771 |
| [3](benchmarks/ea3a0de-reuse-linux-3.json) | Resumed | 1,001.7 | close | 14,944 | 14,944 | 56 | 6,669.4 | 29,348 |
| [4](benchmarks/ea3a0de-reuse-linux-4.json) | Resumed | 966.0 | close | 14,995 | 14,996 | 4 | 1,297.5 | 29,320 |
| [5](benchmarks/ea3a0de-reuse-linux-5.json) | Resumed | 981.8 | keep-alive | 0 | 14,957 | 43 | 2,056.4 | 10,784 |
| [6](benchmarks/ea3a0de-reuse-linux-6.json) | Full | 1,115.7 | keep-alive | 11 | 15,000 | 0 | 630.5 | 10,788 |

Comparing runs 1 and 6 with runs 2 and 5, the median of the two
TLS p50 values went from 1,121 to 1,011 µs with resumption. All 252
eligible connections across the four ticket-enabled runs resumed.
Keep-alive during those handshakes refers to the separate upstream
transport. With resumption enabled, keeping upstream connections
open reduced the measured dial count from 29,939 to one and combined
server allocations from 29,334 to 10,777 B per verified response.
RTT p99 varied substantially. These short runs do not establish a
consistent tail latency gain.

### Development preview

`shnrq dev` now reuses upstream connections within one app revision.
It keeps up to 16 idle connections for up to ten seconds, and retains
up to 16 idle 32 KiB copy buffers. Swapping revisions closes the old
transport's idle connections. Existing responses can finish using
their own transport. This change does not configure a deployed proxy.

```sh
go test ./internal/dev -run '^$' -bench '^BenchmarkPreviewJSON$' -benchtime=1024x -benchmem -cpu=4
```

The [four paired samples](benchmarks/ea3a0de-preview-m2.txt)
compare `7844fa8` with `ea3a0de` on Apple M2, darwin/arm64, Go 1.27.5.
Copy the same `internal/dev/preview_bench_test.go` into both checkouts,
then alternate which build goes first. Each batch sends one warmup
request and 1,024 measured requests on loopback. The browser side
is an in-memory recorder. The application uses a real TCP socket.

| Median per batch | Before | After |
| --- | ---: | ---: |
| Time per request | 141.30 µs | 57.12 µs |
| Allocated per request | 52,473 B | 7,213.5 B |
| Allocations per request | 140 | 79 |
| New upstream connections after warmup | 1,024 | 0 |

These results cover the local development proxy with both optimizations
enabled. The Linux TLS measurements above use a separate test proxy.

## Stage XX HTTP/2 and multiplexing

Use [the two-host setup](#two-private-hosts) with `-backend read`.
The proxy accepts TLS 1.3 with HTTP/1.1 or HTTP/2 and keeps HTTP/1.1
upstream connections open. For direct application TLS, see
[ServeTLS](production.md#https-and-http2).

On the generator, run one variant per fresh edge process.

```sh
export GOMAXPROCS=2
measure() {
  result=$1
  shift
  ./soak -connect 10.44.0.1:9443 -cert cert.pem -json \
    -workers 32 -rate 6000 -windows 2 -out "$result" "$@"
}
measure h1.json -protocol h1
measure h2-one.json -protocol h2
measure h2-four.json -protocol h2 -connections 4
measure h2-many.json -protocol h2 -connections 32
```

Both explicit protocols use Go's `http.Transport.NewClientConn` with
one preflight per data socket. Each worker has at most one request in
flight. HTTP/1.1 uses one socket per worker. HTTP/2 distributes workers
round-robin over a fixed pool, defaulting to one socket. The sampling
connection is separate. The generator checks ALPN, response protocol,
status and payload. Omitting `-protocol` retains the earlier raw
HTTP/1.1 generator, which has different client overhead.

### Linux results

On 15 December 2026, we ran revision `c100fc9` with Go 1.27.5 on two
Alpine Linux arm64 guests (6.12.115-0-virt, two vCPUs, 512 MiB and
GOMAXPROCS=2 each). Both used virtio RNG and a private virtio network
with MTU 1500 on the same Apple M2 host. The build used CGO disabled,
`-trimpath` and `-ldflags="-s -w"`. The order reversed for the second
pass. Each run started a fresh generator and pooled Read edge with
session resumption disabled. The guests stayed up between runs.

Dial + TLS measures the first TCP connection and handshake. First
measures the subsequent request through body verification. After
five seconds of warmup each run scheduled 60,000 JSON requests over
two five-second windows. Peak counts overlapping proxy handlers on
a single connection. Missed starts were at least 10 ms late and never
sent. Total includes scheduling delay. RTT starts at request dispatch.
Percentiles are medians of window percentiles. B/op divides proxy and
backend allocation bytes by verified requests, including sampling costs.

| Run | HTTP | Sockets | Peak | Dial + TLS (ms) | First (ms) | Verified | Missed | Total p99 (ms) | RTT p99 (ms) | Total p99.9 (ms) | B/op |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [1](benchmarks/c100fc9-h2-linux-1.json) | 1.1 | 32 | 1 | 8.536 | 2.470 | 59,844 | 156 | 0.859 | 0.637 | 14.167 | 10,870 |
| [2](benchmarks/c100fc9-h2-linux-2.json) | 2 | 1 | 27 | 7.532 | 1.631 | 59,873 | 127 | 1.262 | 0.966 | 16.180 | 12,253 |
| [3](benchmarks/c100fc9-h2-linux-3.json) | 2 | 4 | 3 | 8.383 | 1.815 | 60,000 | 0 | 1.045 | 0.797 | 1.676 | 12,247 |
| [4](benchmarks/c100fc9-h2-linux-4.json) | 2 | 32 | 1 | 7.396 | 1.491 | 59,459 | 541 | 7.205 | 4.639 | 17.335 | 12,265 |
| [5](benchmarks/c100fc9-h2-linux-5.json) | 2 | 32 | 1 | 8.108 | 2.005 | 60,000 | 0 | 1.249 | 0.950 | 1.981 | 12,246 |
| [6](benchmarks/c100fc9-h2-linux-6.json) | 2 | 4 | 3 | 8.766 | 1.563 | 60,000 | 0 | 0.987 | 0.756 | 1.484 | 12,245 |
| [7](benchmarks/c100fc9-h2-linux-7.json) | 2 | 1 | 8 | 7.145 | 1.449 | 60,000 | 0 | 1.060 | 0.803 | 1.655 | 12,241 |
| [8](benchmarks/c100fc9-h2-linux-8.json) | 1.1 | 32 | 1 | 7.232 | 1.316 | 60,000 | 0 | 0.717 | 0.535 | 1.150 | 10,873 |

Across both passes, the following summaries cover four windows per
configuration. The throughput denominator is 20 scheduled seconds.

| Protocol | Data sockets | Verified/s | Missed out of 120,000 | Total p99 (ms) | Total p99.9 (ms) | B/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| HTTP/1.1 | 32 | 5,992.20 | 156 | 0.740 | 1.240 | 10,872 |
| HTTP/2 | 1 | 5,993.65 | 127 | 1.083 | 1.675 | 12,247 |
| HTTP/2 | 4 | 6,000.00 | 0 | 1.024 | 1.513 | 12,246 |
| HTTP/2 | 32 | 5,972.95 | 541 | 1.315 | 2.098 | 12,256 |

Four HTTP/2 connections met the schedule in both passes with one
eighth as many data sockets as HTTP/1.1. HTTP/1.1 had the lowest
median p99 and allocated fewer bytes per request. The first pass
with 32 HTTP/2 sockets accounted for all 541 misses in that pair.
These short fixed-rate runs measure a single workload on a shared
host. They cannot establish maximum throughput or a universal pool
size. Repeat with your own latency, payloads and traffic mix.

## Stage XXI direct TLS and memory

This experiment isolates the cost of forwarding requests to a loopback
backend. Use [the same two private hosts](#two-private-hosts), a dedicated
test certificate and the same binary on both. Select one server path per
process. The default remains `read`.

| Server option | Request path |
| --- | --- |
| `-backend direct` | TLS listener → Shanraq handler |
| `-backend standard` | TLS listener → reverse proxy → loopback HTTP/1.1 → Go server → Shanraq handler |
| `-backend read` | TLS listener → reverse proxy → loopback HTTP/1.1 → Read server → Shanraq handler |

All three use `shanraq.ServeTLS`, the same connection probe, production
host policy, response headers, request IDs, monitoring and alternating
JSON item lookups. Direct mode has no upstream sockets or proxy buffers.
It rejects `-unpooled` and `-no-reuse`. The [application guide](production.md#https-and-http2)
also shows how to start a direct HTTPS application with `RunTLS`.

On the server, replace `direct` with the backend under test.

```sh
GOMAXPROCS=2 ./soak edge -listen 10.44.0.1:9443 -peer 10.44.0.2 \
  -cert cert.pem -key key.pem -backend direct -ttl 20s
```

On the generator, start about two seconds later and use a unique report
name for each run. For the direct HTTP/1.1 control replace
`-protocol h2 -connections 4` with `-protocol h1` (32 data sockets).

```sh
GOMAXPROCS=2 ./soak -connect 10.44.0.1:9443 -cert cert.pem \
  -json -workers 32 -rate 6000 -windows 2 -protocol h2 -connections 4 \
  -out direct-01.json
./soak -report direct-01.json
```

### Linux runs on 16 December 2026

Revision `edee6e7`, Go 1.27.5, CGO disabled, `-trimpath -ldflags="-s -w"`.
The two Alpine Linux arm64 guests (6.12.115-0-virt) each had two vCPUs,
512 MiB RAM and virtio RNG. They shared an Apple M2 host and a private
virtio link with MTU 1500. Every run started new processes. Connect
includes the first TCP dial and full TLS 1.3 handshake. First measures
the subsequent request through response verification. Session resumption
was disabled.

After five seconds of warmup each run scheduled 60,000 requests over
two five-second windows. p99 and p99.9 include client scheduling delay.
RTT starts at dispatch. Reported percentiles are medians of window
percentiles over verified responses. Starts at least 10 ms late count
as missed and are excluded from latency samples.

B/req and objects/req divide the changes in Go's heap allocation
counters by the total verified count. They include the server, any
proxy work and the separate sampling endpoint. GC counts completed
cycles. Live MiB is the median sampled live heap after the last GC.
The client runs separately. These metrics measure the Go heap.
Measure RSS separately to size a deployment.

### Direct and proxied requests

Each row combines three runs (180,000 scheduled starts). All HTTP/2
runs used four connections and 32 workers. The HTTP/1.1 control used
32 connections, one per worker. The proxy cases used keep-alive and
pooled copy buffers.

| Path | Verified | Missed | p99 ms | p99.9 ms | RTT p99 ms | B/req | Objects/req | GC | Live MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Read proxy | 179,787 | 213 | 1.519 | 6.031 | 0.557 | 12,278 | 158.41 | 1,133 | 1.76 |
| Direct H2 | 179,718 | 282 | 1.804 | 6.388 | 0.632 | 4,340 | 59.05 | 297 | 1.10 |
| Standard proxy | 179,920 | 80 | 1.388 | 1.973 | 0.519 | 13,611 | 168.33 | 1,228 | 1.74 |
| Direct H1 | 179,746 | 254 | 1.721 | 8.150 | 0.428 | 2,946 | 27.01 | 221 | 1.38 |

For these JSON responses, direct HTTP/2 reduced allocated bytes per
verified request by 64.65% versus the Read proxy and 68.11% versus
the standard proxy. The change removes an entire forwarding step.
It does not measure a change to Go's HTTP/2 implementation.

The memory saving did not translate into lower p99. Direct HTTP/2
showed a higher median p99 and missed more starts than either proxy.
Direct HTTP/1.1 allocated the fewest bytes per request. The standard
proxy recorded the fewest misses. The individual runs below show
substantial p99.9 variation even within one configuration.

<details>
<summary>All twelve runs in execution order, including cold timings and raw reports</summary>

| Run | Path | Connect ms | First ms | Verified | Missed | p99 ms | p99.9 ms | RTT p99 ms | B/req | Objects/req | GC | Live MiB |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [1](benchmarks/edee6e7-direct-linux-01.json) | Read proxy | 8.952 | 2.982 | 59,973 | 27 | 1.503 | 8.378 | 0.549 | 12,281 | 158.42 | 381 | 1.76 |
| [2](benchmarks/edee6e7-direct-linux-02.json) | Direct H2 | 7.817 | 1.095 | 59,869 | 131 | 2.357 | 12.446 | 0.748 | 4,340 | 59.05 | 99 | 1.10 |
| [3](benchmarks/edee6e7-direct-linux-03.json) | Standard proxy | 7.722 | 1.969 | 60,000 | 0 | 1.296 | 1.901 | 0.484 | 13,612 | 168.33 | 421 | 1.87 |
| [4](benchmarks/edee6e7-direct-linux-04.json) | Direct H1 | 7.972 | 0.648 | 59,828 | 172 | 4.184 | 9.951 | 0.757 | 2,947 | 27.02 | 74 | 1.38 |
| [5](benchmarks/edee6e7-direct-linux-05.json) | Direct H1 | 8.002 | 0.687 | 60,000 | 0 | 1.720 | 1.898 | 0.326 | 2,947 | 27.01 | 74 | 1.38 |
| [6](benchmarks/edee6e7-direct-linux-06.json) | Standard proxy | 8.507 | 2.015 | 59,953 | 47 | 1.483 | 9.052 | 0.606 | 13,609 | 168.29 | 386 | 1.68 |
| [7](benchmarks/edee6e7-direct-linux-07.json) | Direct H2 | 8.352 | 1.253 | 59,849 | 151 | 1.836 | 18.622 | 0.696 | 4,342 | 59.05 | 99 | 1.09 |
| [8](benchmarks/edee6e7-direct-linux-08.json) | Read proxy | 4.604 | 1.197 | 59,892 | 108 | 1.685 | 15.322 | 0.726 | 12,275 | 158.40 | 380 | 1.77 |
| [9](benchmarks/edee6e7-direct-linux-09.json) | Standard proxy | 8.418 | 2.183 | 59,967 | 33 | 1.468 | 6.263 | 0.568 | 13,611 | 168.36 | 421 | 1.74 |
| [10](benchmarks/edee6e7-direct-linux-10.json) | Read proxy | 8.358 | 1.779 | 59,922 | 78 | 1.578 | 6.018 | 0.606 | 12,277 | 158.40 | 372 | 1.75 |
| [11](benchmarks/edee6e7-direct-linux-11.json) | Direct H1 | 7.940 | 0.710 | 59,918 | 82 | 1.727 | 14.689 | 0.460 | 2,946 | 27.00 | 73 | 1.38 |
| [12](benchmarks/edee6e7-direct-linux-12.json) | Direct H2 | 8.226 | 0.988 | 60,000 | 0 | 1.773 | 1.996 | 0.571 | 4,339 | 59.06 | 99 | 1.10 |

</details>

### Direct HTTP/2 connection counts

We started a fresh VM pair and kept the same server, generator,
workload and rate. Only the generator's `-connections` setting varied.
Each configuration had two runs (120,000 scheduled starts). The order
reversed on the second pass. This series stands alone because host load
can change between sessions.

| Path | Verified | Missed | p99 ms | p99.9 ms | RTT p99 ms | B/req | Objects/req | GC | Live MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 socket | 119,989 | 11 | 1.781 | 2.015 | 0.594 | 4,321 | 58.61 | 192 | 1.02 |
| 4 sockets | 119,672 | 328 | 1.857 | 13.536 | 0.672 | 4,341 | 59.05 | 198 | 1.09 |
| 8 sockets | 120,000 | 0 | 1.783 | 2.046 | 0.609 | 4,339 | 59.04 | 206 | 1.21 |

Eight sockets completed both schedules. One socket had a similar p99,
the lowest sampled live heap and 11 missed starts. Four sockets had
the largest timing swings. Eight sockets ran back-to-back in the
middle of the sequence. Two runs per setting on a shared host cannot
separate the effect of connection count from changes in host load.

<details>
<summary>All six direct HTTP/2 runs, including cold timings and raw reports</summary>

| Run | Path | Connect ms | First ms | Verified | Missed | p99 ms | p99.9 ms | RTT p99 ms | B/req | Objects/req | GC | Live MiB |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [1](benchmarks/edee6e7-sockets-linux-01.json) | 1 socket | 8.551 | 1.400 | 59,989 | 11 | 1.844 | 6.798 | 0.693 | 4,322 | 58.58 | 96 | 1.03 |
| [2](benchmarks/edee6e7-sockets-linux-02.json) | 4 sockets | 7.717 | 1.358 | 59,943 | 57 | 1.830 | 7.472 | 0.612 | 4,340 | 59.05 | 99 | 1.10 |
| [3](benchmarks/edee6e7-sockets-linux-03.json) | 8 sockets | 8.253 | 1.041 | 60,000 | 0 | 1.811 | 2.102 | 0.620 | 4,339 | 59.03 | 103 | 1.21 |
| [4](benchmarks/edee6e7-sockets-linux-04.json) | 8 sockets | 8.240 | 1.078 | 60,000 | 0 | 1.755 | 2.001 | 0.586 | 4,340 | 59.04 | 103 | 1.21 |
| [5](benchmarks/edee6e7-sockets-linux-05.json) | 4 sockets | 8.400 | 1.026 | 59,729 | 271 | 1.873 | 17.314 | 0.713 | 4,342 | 59.05 | 99 | 1.09 |
| [6](benchmarks/edee6e7-sockets-linux-06.json) | 1 socket | 7.889 | 1.044 | 60,000 | 0 | 1.781 | 1.985 | 0.589 | 4,320 | 58.64 | 96 | 1.02 |

</details>

These are short fixed-rate experiments. They measure neither peak
throughput nor production traffic. Choose the TLS path according to
your deployment requirements, then repeat with representative traffic,
more windows and a randomized order. The benchmark controls the client
pool. The application does not impose that socket count on callers.

## Stage XXII HTTP/2 tail latency and scheduling

A request due at 10 ms starts at 11.5 ms and finishes at 12.1 ms.
Its scheduled latency is 2.1 ms. Only 0.6 ms elapsed during the HTTP
exchange. To understand the other 1.5 ms, check when that worker
finished its previous request.

The generator keeps the last verified completion for each worker across
five-second windows. For every verified request taking at least 2 ms
from its scheduled start, it counts the largest of three components.

| Report field | Component |
| --- | --- |
| `Tail.Busy` | Time from the scheduled start until the worker completed an earlier request, or zero if free |
| `Tail.Dispatch` | Remaining start delay, including timer wakeup, scheduling and generator bookkeeping |
| `Tail.RTT` | Time from dispatch through response verification, including client queueing, transport and server work |

The components add up for each individual request. Ties favor RTT,
then busy time. These counts describe where time elapsed. They cannot
identify an OS or server cause on their own. Read lag and RTT percentiles
separately because their ranks can refer to different requests.

Starts at least 10 ms late remain missed and never enter the percentiles
or the three verified counts. `Tail.MissedBusy` counts the subset whose
worker was still occupied at the cutoff. The `≥2 ms or missed` line in
`soak -report` adds the three verified counts and all missed starts once.

### Reproduce the scheduling comparison

Start a fresh [direct TLS server](#stage-xxi-direct-tls-and-memory)
for each run. On the other host use the same command with `-lead 0`,
`-lead 250us` and `-lead 1ms`, writing a different file each time.

```sh
GOMAXPROCS=2 ./soak -connect 10.44.0.1:9443 -cert cert.pem \
  -json -workers 32 -rate 6000 -windows 2 -protocol h2 -connections 4 \
  -lead 250us -out lead-250us-01.json
./soak -report lead-250us-01.json
```

By default workers sleep until the scheduled time. A positive lead
wakes each worker up to 1 ms early. It yields with `runtime.Gosched`
and checks the monotonic clock until due. The worker never sends early
or retries a missed slot. Concurrent workers can keep multiple cores
busy. On Linux and macOS, `ClientCPUUS` measures process user and system
CPU time between samples, including report processing that overlaps
the next window. Divide by scheduled time to estimate the number of
cores used. Older reports lack this breakdown. The server configuration
and public throughput benchmark are unchanged.

On a Linux generator, try `-nanosleep` with the default zero lead.
This uses a blocking system call and recomputes the remaining time after
an interruption. Each sleeping worker can occupy an OS thread, so the
option accepts at most 32 workers. The default Go timer has no such
thread cost. Reports from Linux can be replayed on any supported OS.
The network smoke test checks alternative timers separately. All six
archived server comparisons use the default timer.

### Linux measurements on 16 December 2026

The [stage XXI test environment](#stage-xxi-direct-tls-and-memory)
used two Linux arm64 guests on one Apple M2, each with two vCPUs and
512 MiB RAM. We repeated that setup with Go 1.27.5, a private virtio
link and GOMAXPROCS=2 on both ends. Every run started new processes
and four direct HTTP/2 connections with TLS 1.3 and resumption off.
The generator alternated JSON item lookups across 32 workers.
Each cold connection and first response in the run tables refers to
the first socket. Five seconds of warmup precede two measured five-second
windows at 6,000 scheduled starts/s.

Each configuration has three runs. The tables show medians of window
percentiles, sums of counts and ratios of totals. CPU is generator CPU
seconds per scheduled second. B/req is server allocation per verified
request. The last column in the component table includes missed starts
in both the numerator and the denominator.

#### Early wakeup experiment

Revision `a96fb3a`. Each lead occupied each position in a block of
three once.

| Lead | Verified | Missed | p99 ms | p99.9 ms | Lag p99.9 ms | RTT p99.9 ms | CPU | B/req |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 0 | 179,786 | 214 | 1.596 | 8.202 | 4.145 | 4.179 | 0.303 | 4,339 |
| 250 µs | 179,929 | 71 | 3.505 | 5.503 | 2.057 | 5.343 | 1.049 | 4,356 |
| 1 ms | 179,901 | 99 | 5.145 | 12.351 | 6.777 | 8.701 | 1.948 | 4,346 |

| Lead | Busy | Dispatch | RTT | Busy at cutoff | ≥2 ms or missed |
| --- | ---: | ---: | ---: | ---: | ---: |
| 0 | 239 | 143 | 159 | 154 | 0.419% |
| 250 µs | 224 | 2,083 | 7,133 | 50 | 5.284% |
| 1 ms | 390 | 84 | 109,831 | 76 | 61.336% |

Both positive leads increased p99 in every block. The 250 µs lead had
a lower median p99.9 and fewer misses, but used over three times as much
generator CPU and increased the fraction missing the 2 ms target.
At 1 ms, the generator used nearly two cores and most slow transfers
spent the largest part of their time in the HTTP exchange. That includes
the time for the client to process responses. Keep the zero lead for
normal comparisons.

<details>
<summary>All nine runs in order, cold timings and raw reports</summary>

| Run | Lead | Connect ms | First ms | Verified | Missed | p99 ms | p99.9 ms | Lag p99.9 ms | RTT p99.9 ms | CPU |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [1](benchmarks/a96fb3a-pacing-linux-01.json) | 0 | 6.743 | 0.769 | 59,936 | 64 | 1.596 | 9.084 | 4.803 | 4.162 | 0.307 |
| [2](benchmarks/a96fb3a-pacing-linux-02.json) | 250 µs | 8.741 | 1.338 | 59,962 | 38 | 3.312 | 9.650 | 4.929 | 7.232 | 1.048 |
| [3](benchmarks/a96fb3a-pacing-linux-03.json) | 1 ms | 7.747 | 1.155 | 59,977 | 23 | 5.099 | 9.766 | 3.979 | 7.162 | 1.946 |
| [4](benchmarks/a96fb3a-pacing-linux-04.json) | 250 µs | 6.927 | 0.927 | 60,000 | 0 | 3.126 | 4.884 | 1.953 | 4.820 | 1.046 |
| [5](benchmarks/a96fb3a-pacing-linux-05.json) | 1 ms | 7.420 | 1.068 | 59,932 | 68 | 5.277 | 13.882 | 7.693 | 11.026 | 1.946 |
| [6](benchmarks/a96fb3a-pacing-linux-06.json) | 0 | 7.908 | 1.119 | 60,000 | 0 | 1.533 | 1.790 | 1.303 | 0.825 | 0.304 |
| [7](benchmarks/a96fb3a-pacing-linux-07.json) | 1 ms | 7.866 | 1.388 | 59,992 | 8 | 5.107 | 9.656 | 4.904 | 7.415 | 1.951 |
| [8](benchmarks/a96fb3a-pacing-linux-08.json) | 0 | 7.866 | 1.007 | 59,850 | 150 | 1.848 | 20.340 | 7.183 | 15.161 | 0.298 |
| [9](benchmarks/a96fb3a-pacing-linux-09.json) | 250 µs | 4.741 | 0.446 | 59,967 | 33 | 4.006 | 10.448 | 5.278 | 9.478 | 1.052 |

</details>

#### Go timers and Linux nanosleep

Revision `f595047`. We started a fresh pair of guests, kept the lead
at zero and varied only the generator timer. Each pair has one default
Go run and one Linux `-nanosleep` run. The second pair reverses the order.
Compare within this series because host scheduling varies between sessions.

| Timer | Verified | Missed | p99 ms | p99.9 ms | Lag p99.9 ms | RTT p99.9 ms | CPU | B/req |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Go | 179,894 | 106 | 1.782 | 2.041 | 1.568 | 0.873 | 0.292 | 4,340 |
| Linux | 179,642 | 358 | 0.468 | 6.808 | 3.819 | 3.940 | 0.383 | 4,340 |

| Timer | Busy | Dispatch | RTT | Busy at cutoff | ≥2 ms or missed |
| --- | ---: | ---: | ---: | ---: | ---: |
| Go | 164 | 268 | 137 | 65 | 0.375% |
| Linux | 424 | 55 | 836 | 342 | 0.929% |

Linux nanosleep reduced the median window p99 by 74% and increased
generator CPU by 31%. Server bytes per verified request were essentially
unchanged. The final Linux run alone accounted for 287 of 358 misses.
Across all six measured windows per setting, nanosleep had a higher
median p99.9 and a higher fraction missing the 2 ms target. Keep the
Go timer as the default. Use nanosleep to test sensitivity to dispatch
timing and check the worst windows before drawing conclusions.

<details>
<summary>All six runs in order, cold timings and raw reports</summary>

| Run | Timer | Connect ms | First ms | Verified | Missed | p99 ms | p99.9 ms | Lag p99.9 ms | RTT p99.9 ms | CPU |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [1](benchmarks/f595047-timer-linux-01.json) | Go | 8.367 | 1.096 | 60,000 | 0 | 1.782 | 2.035 | 1.568 | 0.853 | 0.292 |
| [2](benchmarks/f595047-timer-linux-02.json) | Linux | 8.383 | 1.174 | 59,949 | 51 | 0.421 | 9.218 | 3.802 | 6.493 | 0.383 |
| [3](benchmarks/f595047-timer-linux-03.json) | Linux | 8.040 | 1.161 | 59,980 | 20 | 0.517 | 6.747 | 4.063 | 3.890 | 0.379 |
| [4](benchmarks/f595047-timer-linux-04.json) | Go | 8.220 | 1.074 | 59,939 | 61 | 1.805 | 8.315 | 4.734 | 6.575 | 0.293 |
| [5](benchmarks/f595047-timer-linux-05.json) | Go | 7.728 | 0.871 | 59,955 | 45 | 1.807 | 8.619 | 4.236 | 4.139 | 0.291 |
| [6](benchmarks/f595047-timer-linux-06.json) | Linux | 6.387 | 1.094 | 59,713 | 287 | 6.759 | 12.685 | 4.890 | 10.466 | 0.388 |

</details>

These short tests measure scheduled traffic on one shared host. They
cannot establish peak throughput or a production server speedup. Repeat
on separate hosts with longer windows of observation before setting a
latency budget.

## Stage XXIII HTTP/2 stream contention and server-side profiling

How much does a small response wait when it shares an HTTP/2 connection
with a 256 KiB transfer? Compare the small-response RTT with handler
occupancy and write-side blocking. An overlap means the new handler
entered while another was active on the same socket. It does not
establish lock contention.

### Repeat on two private hosts

Follow the [private network setup](#two-private-hosts) and use a fresh
edge process per run. Start the client about two seconds later.

```sh
# Server
GOMAXPROCS=2 ./soak edge -listen 10.44.0.1:9443 -peer 10.44.0.2   -cert cert.pem -key key.pem -backend direct -ttl 20s   -stream-stats -max-streams 256

# Generator
GOMAXPROCS=2 ./soak -connect 10.44.0.1:9443 -cert cert.pem   -protocol h2 -connections 1 -mixed -workers 32 -rate 3000   -windows 2 -out streams-01.json
./soak -report streams-01.json
```

The edge advertises a per-connection stream limit from 1 to 256
(default 256). Vary `-max-streams` on the edge or `-connections` on
the generator. The existing client keeps its connection count fixed.
The limit applies to open streams. The observed handler peak can be
lower, as handler completion can precede the final HTTP/2 write.

Optional `-stream-stats` measures elapsed time around the data handler,
including synchronous writes. Control requests are excluded. Server
durations exclude queueing before entry and any work after return.
Each completed handler increments a single bin in `Handlers.Solo` or
`Handlers.Overlap` according to concurrency at entry. The inclusive
upper bounds in microseconds are 5, 10, 25, 50, 100, 250, 500, 1000,
2000, 5000 and 10000, followed by an overflow bin. The summaries show
the upper bound of the nearest-rank p99 bin, or >10000 for overflow.
Independent counter swaps count each completion once. Completions near
sample boundaries can land in a different window from the client slot.
Linux and macOS report server process CPU seconds per scheduled second.

### Mixed transfers on 16 December 2026

Revision `6a091f4`, Go 1.27.5, CGO disabled, `-trimpath`. Two Alpine
Linux arm64 guests (6.12.115-0-virt) on one Apple M2 each had two vCPUs,
512 MiB and a private virtio link. Direct TLS 1.3, no resumption, Go
timers, zero lead. Each run measured the first connection and first
response separately, warmed up for five seconds and then scheduled
30,000 starts in two five-second windows. Each group of 16 included
one 256 KiB response and fifteen 128-byte responses.

Rows combine two unprofiled runs in reversed order. Client times are
medians of four window percentiles in ms. Scheduled p99 and p99.9 include
start delay. Small and large are RTT p99 from dispatch. Misses at 10 ms
or more of lag are excluded from percentiles. Peak counts simultaneous
handlers on one connection. The overlap share uses all sampled handler
completions. Solo and shared p99 are pooled histogram bounds in µs.
CPU is server CPU seconds divided by scheduled seconds.

| Sockets | Limit | Verified | Missed | p99 | p99.9 | Small | Large | Peak | Overlap | Share | Solo ≤ | Shared ≤ | CPU |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 256 | 59,935 | 65 | 1.766 | 10.999 | 0.683 | 0.997 | 3 | 6,474 | 10.80% | 500 | 500 | 0.186 |
| 1 | 4 | 59,816 | 184 | 2.071 | 19.394 | 1.043 | 1.396 | 3 | 6,172 | 10.32% | 500 | 500 | 0.189 |
| 4 | 256 | 59,972 | 28 | 1.591 | 9.913 | 0.502 | 0.872 | 3 | 63 | 0.11% | 500 | 10000 | 0.179 |

With a limit of 256, four sockets reduced overlap from 10.80% to 0.11%.
Small-response RTT p99 fell from 0.683 to 0.502 ms. The shared p99
bound for four sockets reflects just 63 observations and depends on
the slowest one. With one socket, lowering the stream limit to four
did not improve the measured tail. There were only two runs per setting
on a shared host. There is no change to application defaults.

<details>
<summary>All eight runs in order with raw reports, including two profiling runs</summary>

Connect and first refer to the first data socket. Times are in ms.
Rows 7 and 8 are diagnostic only.

| Run | Sockets | Limit | Connect | First | Verified | Missed | p99 | p99.9 | Small | Large |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [1](benchmarks/6a091f4-streams-linux-01.json) | 1 | 256 | 8.165 | 0.854 | 29,950 | 50 | 1.767 | 11.860 | 0.683 | 1.011 |
| [2](benchmarks/6a091f4-streams-linux-02.json) | 1 | 4 | 8.379 | 1.065 | 29,845 | 155 | 2.004 | 35.586 | 0.922 | 1.242 |
| [3](benchmarks/6a091f4-streams-linux-03.json) | 4 | 256 | 5.527 | 1.067 | 29,991 | 9 | 2.737 | 9.913 | 0.808 | 1.673 |
| [4](benchmarks/6a091f4-streams-linux-04.json) | 4 | 256 | 7.586 | 1.278 | 29,981 | 19 | 1.587 | 10.803 | 0.483 | 0.801 |
| [5](benchmarks/6a091f4-streams-linux-05.json) | 1 | 4 | 8.386 | 1.116 | 29,971 | 29 | 2.600 | 19.269 | 1.783 | 2.166 |
| [6](benchmarks/6a091f4-streams-linux-06.json) | 1 | 256 | 7.839 | 1.446 | 29,985 | 15 | 1.733 | 8.194 | 0.664 | 0.953 |
| [7](benchmarks/6a091f4-streams-linux-07.json) | 1 | 256 | 7.759 | 1.111 | 29,998 | 2 | 1.782 | 8.326 | 0.683 | 1.069 |
| [8](benchmarks/6a091f4-streams-linux-08.json) | 4 | 256 | 2.694 | 0.435 | 29,956 | 44 | 1.729 | 12.511 | 0.639 | 1.317 |

</details>

### Local profiles

Add `-profile-dir profiles-01` to the edge command for a separate
diagnostic run. Use a new directory on the server. After shutdown,
inspect the files locally with the matching binary.

```sh
go tool pprof -top ./soak profiles-01/cpu.pprof
go tool pprof -top -cum -unit=ms ./soak profiles-01/block.pprof
go tool pprof -top -unit=ms ./soak profiles-01/mutex.pprof
```

If the toolchain omits the pprof executable, build it with
`go build -o pprof cmd/pprof` and substitute `./pprof` for `go tool pprof`.
The benchmark opens no profiling endpoint. Keep raw profiles private.
The samples cover the edge lifetime including setup, warmup, measurement
and shutdown. Mutex profiling samples one in ten events. The block
sampling rate is 1,000,000 ns. Delays accumulate across goroutines
and include idle waits. Never add nested stack totals or treat them
as per-request latency.

| Sample | One socket (run 7) | Four sockets (run 8) |
| --- | ---: | ---: |
| CPU time sampled | 2.67 s | 2.59 s |
| Flat CPU in Linux Syscall6 | 28.84% | 38.61% |
| Cumulative block time under HTTP/2 writeChunk | 1,585 ms | 873 ms |
| Cumulative block time under writeDataFromHandler | 1,064 ms | 596 ms |
| Sampled mutex delay | 10.83 ms | 3.78 ms |

The HTTP/2 write path accounted for less cumulative blocking in run 8,
but its scheduled p99.9 was higher. These single profiles suggest testing
response-size isolation next. They cannot identify the cause of an
individual slow request.

## Memory and allocation engineering

The [handler results](benchmarks/a6b0323-allocations.txt) isolate the
monitor and use a parameterized JSON route with a reusable output sink.
On Apple M2 with Go 1.27.5, all four samples gave these per-call costs.
The socket, HTTP parser and server response framing are outside this test.

| Handler | Allocations before → after | Bytes before → after |
| --- | ---: | ---: |
| Bare lookup | 2 → 2 | 48 → 48 |
| Metrics only | 3 → 2 | 96 → 48 |
| Monitor with request ID | 7 → 5 | 512 → 464 |
| Monitor with JSON logging | 8 → 6 | 672 → 624 |

The monitor resets and pools its temporary response recorder after the
handler and logging finish. The standard server stores the request ID and
its mutable response header slot in one allocation. The loopback server
can [defer the mutable fields](#deferred-response-headers). In both cases
changing the header leaves the context ID intact.
The independent server comparison runs without this middleware.
The [current handler budgets](benchmarks/profile-http.md) include storage
for response headers and adjacent security policy fields alongside the
metadata for a monitored lookup.

Run `make perf-allocations` to check handler allocation budgets, zero heap
allocations in the buffered scanner and a maximum of four for the complete
repeated-header read with a simple path and query. CI includes this
target in `make perf-ci` without race or coverage instrumentation. The
parser tests use 1,000 calls after warmup. The lifecycle test averages
ten batches of 1,024 requests to include fractional costs. Its limits
are 5.10 allocations per JSON or `Err` request and 8.25 with `Done`.
The monitored string test checks for zero allocations per write after
warmup for a 32 KiB GET and a 1 MiB HEAD representation. It isolates
the handler and response writer from request parsing and network I/O.

The same target checks a warmed `view.StaticHTML` response (one allocation)
and a 64 KiB bounded copy through `Monitor.Measure` (three allocations).
The monitor delegates to the transport's `io.ReaderFrom` when available.
Otherwise it reuses a cleared 32 KiB scratch buffer for streamed copies,
except for bounded reads of 1 KiB or less. The pool can be emptied by
garbage collection. Allow for one buffer per concurrent fallback copy.

For a differential check of request parsing and stream boundaries, run
`go test -run '^$' -fuzz=FuzzRequestParity -fuzztime=30s ./readhttp`.

## Regression checks

`make perf-check` fails on a median RPS loss or p95 or p99 increase greater
than 30% by default. A change exactly at the threshold passes. Reports must
match on format version, Go version, OS, architecture, GOMAXPROCS, workload
settings, case names and number of samples. Host identity and background
load are not detected. Recreate your baseline when the workload changes.

CI runs `make perf-ci` on pushes and pull requests. It compiles today's
harness twice against different framework revisions, then runs both on
the same runner. The default Git reference is `HEAD^`, the first parent of
the checkout. The comparison uses five rounds of 10,000 requests per
case, eight workers and 500 warmup requests. The two builds alternate
which one runs first each round. Each starts a fresh process per round
and rotates through the cases in the same order. The first round writes
fresh files and subsequent rounds use `-resume` to append verified samples
from the same environment, settings and case names. Keep the build and
workload unchanged when resuming a report manually. The default 50% threshold
aims to catch large regressions on noisy shared runners. Inspect both sets
of medians in the job log and rerun warnings on dedicated hardware.

```sh
PERF_BASE=HEAD PERF_TOLERANCE=25 make perf-ci
```

The example compares uncommitted edits against HEAD. Git history for the
chosen reference is required. The CI workflow checks out two commits.
The comparison job uses the standard library and does not download drivers.

## Compare two revisions

Run `PERF_BASE=2489420 make perf-pair` on Linux or macOS with Git, Bash
and Go 1.27.5. The command builds a single test harness against the reference
commit and the working tree in separate, offline modules. The default
reference is the first parent of HEAD. Use `PERF_BASE=HEAD` to measure local
edits. Keep a clean checkout when publishing a result.

The command prints medians and writes all samples to `bin/perf/pair.json`.
This two-build format is separate from the multi-server snapshot used by
the [charts](https://shanraq.com/benchmarks). The CI job uploads the paired
report as a separate artifact.

Each build serves both JSON routes. The order of the builds, routes and worker
counts alternates between eight rounds. For each build and route, a round
starts eight fresh processes in sequence. Each process serves a cold request
and a second correctness probe. Only the last one continues into the warm
measurements. This gives 64 cold starts and eight warm batches per worker
count for each route and build. Both builds use the [same protocol](#protocol)
for connection setup, validation, warmup and memory counters.

### Performance Optimization II

[Raw samples](benchmarks/4a73de7.json) from the
[paired CI run](https://github.com/DauletBai/shanraq.com/actions/runs/49480686475/job/152323132600)
compare `2489420` and `4a73de7` on one Linux amd64 runner with four logical
CPUs, AMD EPYC 9V45, Go 1.27.5 and `GOMAXPROCS=2` per process.
The separate multi-server benchmark measures the revision printed on the chart.

| Route | Cold first request, µs | Launch through first response, µs |
| --- | ---: | ---: |
| GET /items/42 | 419.5 → 344.5 | 2,688.7 → 2,478.0 |
| GET /items | 397.3 → 355.4 | 2,512.3 → 2,534.6 |

| Route | Workers | Warm requests/s | p95, µs | p99, µs | Server allocations/request |
| --- | ---: | ---: | ---: | ---: | ---: |
| GET /items/42 | 1 | 16,408 → 17,078 | 74.9 → 71.8 | 109.1 → 97.3 | 21.00 → 20.00 |
| GET /items/42 | 8 | 63,318 → 64,170 | 251.7 → 244.5 | 499.0 → 474.2 | 21.01 → 20.01 |
| GET /items | 1 | 16,249 → 16,770 | 75.5 → 73.1 | 109.2 → 106.7 | 20.01 → 19.00 |
| GET /items | 8 | 63,096 → 65,276 | 246.2 → 239.2 | 495.1 → 475.9 | 20.01 → 19.01 |

The first request improved on both routes. Total launch time for the list
rose by about 0.9%. The warm throughput ranges overlap. A local Apple M2
run also showed slower list throughput at eight workers. The most consistent
effect across both hosts was one fewer server allocation per request.
Measure your own application before relying on a throughput gain.

### Local handler costs

[Handler samples](benchmarks/4a73de7-handlers.txt) use Apple M2, macOS arm64,
Go 1.27.5 and eight logical CPUs. Each revision ran six times with
`-benchtime=350ms -benchmem`, alternating which build ran first.
The GET and POST tests include routing. The remaining tests isolate
encoding and header writes. All use a writer that discards the body.

| Case | Median ns/op | Bytes/op | Allocations/op |
| --- | ---: | ---: | ---: |
| JSON GET | 587.75 → 472.45 | 64 → 48 | 3 → 2 |
| JSON POST | 1,256 → 1,303.5 | 136 → 120 | 5 → 4 |
| List of 20 products | 4,471.5 → 2,445.5 | 56 → 32 | 2 → 1 |
| Product pointer | 447.85 → 268.95 | 32 → 32 | 1 → 1 |
| String, 16 KiB | 22,159.5 → 24,922 | 48 → 48 | 2 → 2 |
| String, 128 KiB | 196,493 → 194,783 | 139,584.5 → 139,504 | 3 → 3 |

The POST and 16 KiB string medians increased in this sample. Timing varied
substantially even for the string controls. For example, the 16 KiB case
ranged from 16.6 to 32.8 µs before and 16.6 to 43.2 µs after. All observations,
including outliers, contribute to the medians.

## Generated JSON benchmarks

Performance Optimization III moves field selection and JSON key generation
into [the resource generator](cli.md#generate-a-json-encoder). Run
`make perf-generated` in a clean checkout on Linux or macOS with Bash,
Git and Go 1.27.5. The script works offline and removes its temporary app
on exit. The two builds use the same framework, store and routes. The
reference omits only `internal/products/json_gen.go`.

The script first times the complete handler, including routing and the
in-memory store, with a reusable request and a writer that discards bytes.
It checks the response before each benchmark. Each variant runs four times
at 300 ms per sample, in two pairs with the order reversed.

The HTTP test uses the [paired protocol](#compare-two-revisions) with
three routes. Each build serves one product, a list of 20 products and a
versioned page of 20 products. Each row includes a quoted UTF-8 name, an
integer price and a boolean. The client checks the response against
`encoding/json/v2` and probes a second ID after the first request.
The server never marshals the expected bytes before that request.
Each build and route gets 64 fresh processes and eight warm batches per
worker count. Each batch measures 10,000 requests after 500 warmups.
The script prints handler results and writes the complete HTTP samples
to `bin/perf/generated.json`.

### Generated resource results

[HTTP samples](benchmarks/f611da1.json) and [handler measurements](benchmarks/f611da1-handlers.txt)
come from [one CI job](https://github.com/DauletBai/shanraq.com/actions/runs/49483592847/job/152332838358)
on `f611da1`, Linux amd64, Intel Xeon 6975P-C, four logical CPUs,
Go 1.27.5 and `GOMAXPROCS=2` per process. Each pair shows the median
without the generated file followed by the median with it. The
[HTTP charts](https://shanraq.com/benchmarks) use the generic JSON handler.

| Handler | Time, ns/op | Bytes/op | Allocations/op |
| --- | ---: | ---: | ---: |
| Record | 379.7 → 323.05 | 48 → 48 | 2 → 2 |
| List | 2,829.5 → 2,228 | 1,136 → 1,136 | 4 → 4 |
| Page | 8,094.5 → 4,284 | 1,408 → 1,360 | 7 → 6 |

| Cold GET | First request, µs | Process launch through first response, µs |
| --- | ---: | ---: |
| `/api/products/1` | 298.4 → 273.4 | 2,181.2 → 2,150.3 |
| `/api/products` | 320.5 → 297.0 | 2,194.6 → 2,161.9 |
| `/api/v1/products?limit=20` | 368.0 → 302.9 | 2,282.0 → 2,176.2 |

| Warm GET | Workers | Requests/s | p95, µs | p99, µs | Server allocations/request |
| --- | ---: | ---: | ---: | ---: | ---: |
| Record | 1 | 18,239 → 18,569 | 77.4 → 76.0 | 91.6 → 90.2 | 20.00 → 20.00 |
| Record | 8 | 83,334 → 85,814 | 186.1 → 182.8 | 439.9 → 419.9 | 20.01 → 20.01 |
| List | 1 | 15,853 → 16,306 | 87.9 → 85.8 | 104.7 → 101.8 | 22.01 → 22.02 |
| List | 8 | 70,829 → 71,669 | 222.8 → 223.7 | 490.6 → 482.9 | 22.01 → 22.01 |
| Page | 1 | 13,683 → 15,351 | 99.4 → 90.2 | 116.3 → 107.6 | 25.02 → 24.01 |
| Page | 8 | 60,293 → 69,827 | 264.7 → 233.1 | 530.0 → 494.4 | 25.02 → 24.02 |

The versioned page saw the largest improvement. Its handler took 47.1%
less time and saved one allocation. Throughput over HTTP rose by 15.8%
at eight workers. The original list already had an optimized record path.
Its throughput rose by 1.2% at eight workers while p95 rose by 0.9 µs.
Small differences can change direction on another run.

A [separate Apple M2 run](benchmarks/f611da1-macos.json) from the same
commit used macOS arm64 and Go 1.27.5. With eight workers the page rose
from 37,386 to 41,201 requests/s and the record rose from 54,363 to 59,685.
The list fell from 49,819 to 48,458 requests/s (−2.7%). Its first request
also took longer, 405.0 → 459.2 µs. With one worker the record fell from
14,497 to 14,219 requests/s. An earlier development run that overlapped
other tests also saw lower list throughput at eight workers (40,051 →
37,073 requests/s). Recheck this route on deployment hardware before
assuming a throughput gain.

## HTTP routing and memory

Performance Optimization IV keeps routing decisions in Go's `http.ServeMux`.
The browser 404 middleware records literal GET paths at startup, so normal
GET and HEAD visits to those pages need only one lookup. The index contains
registered paths only. Wildcards, encoded paths and misses still use the
existing fallback. Host-specific routes, redirects and method handling stay
with the standard mux. HTTP monitoring stores the request metadata and its
parent context together. Each request still gets a fresh identifier.

For an empty or simple page-size query, the versioned API reuses a default
cursor scope prepared for that route. Filters, sort orders, cursor values
and encoded parameters still use the full query parser. A plain collection
request skips query parsing when there is no query.

The in-memory store keeps an ascending ID index. Lists seek past the cursor,
skip deleted entries and copy only the requested page. Unfiltered ascending
ID queries read one extra row to detect more results. Other sorts and filters
still use a snapshot. The index costs eight bytes per ID plus spare capacity.
When at least half its entries have been deleted, the store compacts the
index under the write lock. That delete takes linear time. A cluster of
deleted IDs can also make a short page scan more entries than it returns.
PostgreSQL queries and indexes are unchanged.

### Reproduce the comparison

Run `PERF_BASE=7815f4a make perf-routing` from the checkout. The default
reference is the first parent of HEAD. Use `PERF_BASE=HEAD` to measure local
edits. The script creates one temporary application using the current CLI.
Both builds use identical generated source, including the JSON encoder.
Only the framework module replacement changes. Use a reference that
supports generated encoders (starting at `f611da1`).

Both servers run the default HTTP monitor, browser security policy and
custom 404 middleware. The test covers a product record, a list of 20
products, a versioned page of 20 products and an HTML visit to `/catalog`
with `Accept: text/html`. The catalog returns a fixed body to isolate routing
from template execution. The HTTP test checks status, media type and bytes.
It uses the [paired protocol](#compare-two-revisions) with 64 fresh starts
per route and build, then eight warm batches per worker count. Each batch
measures 10,000 requests after 500 warmups. The report goes to
`bin/perf/routing.json`. The separate handler timings exclude network I/O.

### Measured routing results

[Linux HTTP samples](benchmarks/b3945ca.json) and
[handler samples](benchmarks/b3945ca-handlers.txt) come from
[one GitHub Actions job](https://github.com/DauletBai/shanraq.com/actions/runs/49485978422/job/152340680853).
It ran on Linux amd64, AMD EPYC 9V45, four logical CPUs, Go 1.27.5 and
`GOMAXPROCS=2` per process. Each pair shows the median for `7815f4a`
followed by `b3945ca`. These are loopback measurements with in-memory
data. Database latency, TLS and the public site's HTML rendering are
outside the measurement.

| Handler | Time, ns/op | Bytes/op | Allocations/op |
| --- | ---: | ---: | ---: |
| Record | 843.4 → 834.45 | 632 → 608 | 9 → 8 |
| List | 2,223 → 1,915 | 1,720 → 1,488 | 11 → 8 |
| Page | 3,754 → 1,951 | 1,944 → 1,488 | 13 → 8 |
| HTML | 695.7 → 632.25 | 624 → 600 | 9 → 8 |

| Cold GET | First request, µs | Process launch through first response, µs |
| --- | ---: | ---: |
| `/api/products/1` | 348.9 → 349.5 | 2,600.4 → 2,639.1 |
| `/api/products` | 368.9 → 348.9 | 2,648.8 → 2,647.2 |
| `/api/v1/products?limit=20` | 387.6 → 361.7 | 2,676.9 → 2,650.5 |
| `/catalog` | 358.9 → 343.1 | 2,659.4 → 2,649.4 |

| Warm GET | Workers | Requests/s | Change | p95, µs | p99, µs | Bytes/request | Allocations/request |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Record | 1 | 16,311 → 16,472 | +1.0% | 75.0 → 73.5 | 93.9 → 90.1 | 2,963 → 2,938 | 27.01 → 26.01 |
| Record | 8 | 68,926 → 69,557 | +0.9% | 236.8 → 236.9 | 426.0 → 415.5 | 2,963 → 2,939 | 27.01 → 26.01 |
| List | 1 | 15,120 → 15,794 | +4.5% | 80.6 → 76.5 | 110.8 → 100.5 | 4,052 → 3,820 | 29.02 → 26.02 |
| List | 8 | 64,521 → 65,136 | +1.0% | 268.0 → 261.9 | 471.8 → 463.8 | 4,053 → 3,820 | 29.02 → 26.01 |
| Page | 1 | 14,840 → 15,723 | +6.0% | 82.0 → 77.1 | 106.6 → 100.4 | 4,292 → 3,835 | 31.02 → 26.01 |
| Page | 8 | 59,435 → 66,130 | +11.3% | 280.8 → 252.8 | 478.9 → 459.2 | 4,293 → 3,836 | 31.02 → 26.02 |
| HTML | 1 | 15,885 → 16,137 | +1.6% | 76.6 → 75.3 | 94.7 → 92.0 | 2,978 → 2,954 | 28.01 → 27.01 |
| HTML | 8 | 66,583 → 68,277 | +2.5% | 247.2 → 237.8 | 442.7 → 435.7 | 2,979 → 2,954 | 28.01 → 27.01 |

The versioned page saved five allocations per request and handled 11.3%
more requests per second at eight workers. The single record saw little
change. Its cold launch through first response increased by 38.7 µs.
Small differences in these samples may be ordinary run-to-run variation.

### Apple Silicon cross-check

The [Apple M2 run](benchmarks/b3945ca-macos.json) used the same two
commits, Go 1.27.5 and `GOMAXPROCS=2` per process. Median warm
throughput with eight workers was mixed.

| Route | Requests/s | Change | Allocations/request |
| --- | ---: | ---: | ---: |
| Record | 43,606 → 52,706 | +20.9% | 27.01 → 26.01 |
| List | 37,486 → 35,623 | −5.0% | 29.02 → 26.02 |
| Page | 32,485 → 38,605 | +18.8% | 31.02 → 26.02 |
| HTML | 44,899 → 40,892 | −8.9% | 28.01 → 27.01 |

The list's first request increased from 502.0 to 567.4 µs and HTML from
477.8 to 608.2 µs. A development run on the same machine also saw lower
list throughput (40,454 → 38,397 requests/s), while HTML moved in the
opposite direction (42,395 → 47,568 requests/s). Memory savings were
consistent across both hosts. Throughput improvements depend on the route
and host.

A separate [encoder-only comparison](benchmarks/b3945ca-generated-macos.json)
ran `make perf-generated` on the same Mac at `b3945ca`. Both builds used
that revision without middleware. Enabling generated encoding raised list
throughput at eight workers from 47,968 to 50,390 requests/s (+5.0%).
The cold list took longer (485.2 → 527.2 µs). This test changes the encoder,
whereas the routing test changes the framework with the encoder enabled
in both builds. Neither experiment isolates the cause of the Mac list
regression in the full HTTP stack.

## Concurrency and scalability

Performance Optimization V reduces contention in two shared data structures.

- A monitor distributes requests across up to 32 sets of atomic counters.
  The shard count follows GOMAXPROCS at construction. Each request starts
  and finishes on the same shard. Scrapes sum all shards. This trades up to
  8 KiB of counter storage per monitor and more work per scrape for fewer
  concurrent writes to the same cache lines.
- A memory store can retain one immutable first page, up to 100 rows plus
  one lookahead row. After the second eligible read without a write, a hit
  copies the requested slice without taking the store lock. A larger page
  can replace a smaller one. Create, update and delete invalidate the page
  before releasing the write lock. Readers already in progress can finish
  against the prior snapshot. Returned slices are independent. Row values
  must still be immutable. Cursors past the first page, filtered searches,
  snapshots and PostgreSQL queries do not use this shortcut.

### Parallel operations on Apple M2

Run `go test -run '^$' -bench Parallel -benchmem -cpu 8 -benchtime=400ms -count=2 ./observe ./resource`.
To compare with the parent, copy the two new `parallel_test.go` files into
its checkout. The [raw samples](benchmarks/6b5b6c8-parallel.txt) use the
order parent, candidate, candidate, parent with two samples per block.
The table gives medians across four samples per build. Each worker reuses
its own request and response sink for the monitor tests. List tests share
20 rows and update one ID at the indicated frequency per worker.

| Operation | ns/op before → after | B/op before → after |
| --- | ---: | ---: |
| Measure | 229 → 96 | 48 → 48 |
| Full HTTP monitor | 1,048 → 1,003 | 464 → 464 |
| List only | 282 → 231 | 480 → 480 |
| One update per 16 operations | 433 → 273 | 450 → 483 |
| One update per two operations | 294 → 333 | 240 → 241 |

The largest gain was in metrics-only middleware. Mixed reads and writes
allocated more bytes as readers rebuilt the page. With 50% writes the new
median was slower. Parent samples for that case ranged from 217 to 381 ns
and candidate samples from 322 to 356 ns. Repeat on your hardware before
drawing conclusions for a write-heavy store.

### Reproduce the HTTP scaling test

Run `PERF_BASE=e53c8df make perf-scale` at `6b5b6c8` to repeat this comparison.
The default baseline is the first parent of HEAD. The target writes
`bin/perf/scale.json` and requires no external modules. It runs the same
[generated application and middleware](#http-routing-and-memory) for both
builds, including a fixed HTML response. The driver checks the HTTP status,
media type and response body on every request.

Each route and build gets 64 fresh process starts. In each of eight rounds
the final process also serves four warm batches at 1, 8, 32 and 128 clients
in rotating order. Each batch has 500 warmups followed by 10,000 measured
requests. A client has at most one request outstanding. The two builds run
back to back for each route and swap order on the second rotation. Each
process uses GOMAXPROCS=2. The driver and server share a host over loopback.

The tables show parent → candidate. Throughput and p99 are medians of
eight batch results. Cold times are medians of 64 starts. Raw reports
also include p50, p95, bytes and allocations. These tests measure how a
single instance handles more concurrent readers. They exclude WAN latency,
database I/O, HTML template rendering and multi-instance scaling.

[Linux CI run](https://github.com/DauletBai/shanraq.com/actions/runs/49488621025/job/152349445396)
and [handler samples](benchmarks/6b5b6c8-handlers.txt).

### Linux on GitHub Actions

Intel(R) Xeon(R) 6975P-C, linux/amd64, go1.27.5. [Raw measurements](benchmarks/6b5b6c8.json).

| Route | First response (µs) | Process launch through response (µs) |
| --- | ---: | ---: |
| Record | 324 → 315 | 2,195 → 2,182 |
| List | 331 → 324 | 2,186 → 2,164 |
| Page | 341 → 340 | 2,213 → 2,194 |
| HTML | 323 → 304 | 2,154 → 2,162 |

| Route | Clients | Requests/s | Change | p99 (µs) |
| --- | ---: | ---: | ---: | ---: |
| Record | 1 | 17,254 → 17,374 | +0.7% | 96 → 96 |
| Record | 8 | 74,536 → 73,781 | -1.0% | 482 → 482 |
| Record | 32 | 79,165 → 79,113 | -0.1% | 1,404 → 1,393 |
| Record | 128 | 70,781 → 71,622 | +1.2% | 4,916 → 4,975 |
| List | 1 | 15,459 → 15,743 | +1.8% | 109 → 108 |
| List | 8 | 65,221 → 65,635 | +0.6% | 547 → 548 |
| List | 32 | 68,767 → 68,404 | -0.5% | 1,564 → 1,574 |
| List | 128 | 60,458 → 60,804 | +0.6% | 5,489 → 5,388 |
| Page | 1 | 15,415 → 15,625 | +1.4% | 111 → 108 |
| Page | 8 | 64,098 → 65,362 | +2.0% | 558 → 552 |
| Page | 32 | 66,669 → 68,000 | +2.0% | 1,646 → 1,531 |
| Page | 128 | 61,119 → 61,134 | ≈0% | 5,695 → 5,270 |
| HTML | 1 | 17,064 → 17,213 | +0.9% | 98 → 98 |
| HTML | 8 | 72,417 → 73,026 | +0.8% | 511 → 507 |
| HTML | 32 | 75,107 → 75,090 | ≈0% | 1,423 → 1,454 |
| HTML | 128 | 68,391 → 68,395 | ≈0% | 5,064 → 5,136 |

### macOS on Apple Silicon

Apple M2, darwin/arm64, go1.27.5. [Raw measurements](benchmarks/6b5b6c8-macos.json).

| Route | First response (µs) | Process launch through response (µs) |
| --- | ---: | ---: |
| Record | 756 → 804 | 15,130 → 15,765 |
| List | 923 → 827 | 16,244 → 15,881 |
| Page | 813 → 803 | 15,496 → 15,235 |
| HTML | 839 → 749 | 15,667 → 15,712 |

| Route | Clients | Requests/s | Change | p99 (µs) |
| --- | ---: | ---: | ---: | ---: |
| Record | 1 | 10,151 → 9,874 | -2.7% | 213 → 235 |
| Record | 8 | 31,819 → 34,017 | +6.9% | 1,094 → 904 |
| Record | 32 | 29,212 → 30,117 | +3.1% | 3,858 → 3,651 |
| Record | 128 | 24,935 → 25,653 | +2.9% | 13,041 → 11,989 |
| List | 1 | 9,265 → 9,211 | -0.6% | 240 → 239 |
| List | 8 | 29,537 → 29,502 | -0.1% | 1,108 → 1,136 |
| List | 32 | 25,766 → 26,309 | +2.1% | 4,426 → 4,223 |
| List | 128 | 21,549 → 22,423 | +4.1% | 13,935 → 13,700 |
| Page | 1 | 9,606 → 9,110 | -5.2% | 230 → 238 |
| Page | 8 | 29,227 → 29,521 | +1.0% | 1,109 → 1,086 |
| Page | 32 | 26,139 → 26,171 | +0.1% | 4,231 → 4,248 |
| Page | 128 | 22,124 → 21,036 | -4.9% | 13,513 → 15,630 |
| HTML | 1 | 10,100 → 9,889 | -2.1% | 222 → 218 |
| HTML | 8 | 28,911 → 32,614 | +12.8% | 1,269 → 961 |
| HTML | 32 | 29,040 → 28,943 | -0.3% | 3,879 → 3,763 |
| HTML | 128 | 24,378 → 24,484 | +0.4% | 12,994 → 12,435 |

### Reading the results

On Linux the versioned page had a lower p99 in seven of eight rounds at
32 clients. At 128 clients its median p99 fell from 5.70 to 5.27 ms, with
nearly unchanged throughput. Across the Linux tests the throughput changes
ranged from −1.0% to +2.0%.

At eight clients on the M2, HTML throughput rose 12.8% while list throughput
changed by −0.1%. This comparison starts at the end of stage IV. It cannot
establish that the earlier list slowdown has been recovered. At 128 clients
the list gained 4.1%, but the versioned page lost 4.9% and its p99 rose
from 13.51 to 15.63 ms. Its p99 was higher in six of eight paired rounds.
At one client all four M2 throughput medians were lower.

The highest observed candidate throughput on each route was at 32 clients
on Linux and eight on the M2. Adding clients past those points increased
response time on these hosts. The in-process speedups do not predict a
uniform gain over HTTP. Test the actual request mix and latency budget
before changing application concurrency limits.

## Response optimization

Shanraq renders JSON and HTML before committing headers. A render failure
can still return a clean error response. Each request borrows a private
buffer until the response writer returns. The pool keeps buffers with
capacity up to 64 KiB. This cap applies to individual buffers and does
not limit response size or total memory.

The core and versioned APIs share [one response encoder](../internal/respond/).
At registration the handler looks for a typed encoder for the exact model.
Generated encoders access fields directly and append to a request-local
buffer. A custom JSON or text marshaler takes precedence. A wrapper that
embeds the model keeps its own representation. The typed path covers model
values, resource lists and versioned pages. It rejects invalid UTF-8 before
writing headers. The pool discards oversized buffers.

Without a generated encoder, the handler checks the type and prepares JSON keys and
field positions once at registration. This includes a single embedded
input level used by generated resources. The encoder reads those fields
by index with Go reflection, quotes strings with `jsontext.AppendQuote`
and appends integer and boolean values with `strconv`. It supports a single
record, a pointer to one, or a slice of records. Nil pointers produce
`null` and nil slices produce `[]`.

The optimization requires exported fields, explicit simple JSON names
and built-in strings, integers or booleans. Tag options, custom methods,
named scalar types, ambiguous field names and more complex shapes use
`encoding/json/v2`. The general encoder receives addressable values to
avoid a reflective copy. Pointer and interface results go directly to it.
All paths set the JSON content type and `X-Content-Type-Options: nosniff`
on successful JSON responses. An HTTP 204 skips encoding. Versioned API
errors keep their problem document format.

If the reflection-based record encoder detects invalid UTF-8 or exceeds its working budget,
it discards its partial output and retries with the standard encoder.
After an oversized buffer or a retry, the endpoint uses ordinary marshaling
until it observes two small responses of at most 32 KiB each. The size
hint affects allocation strategy only. Each response owns its headers.
No application object or response body is cached for a later caller.

### Handler measurements

On Apple M2, macOS arm64, Go 1.27.5, GOMAXPROCS 8, these are the medians
of five runs per build with a 400 ms benchmark duration. The old build
uses commit `97d8a66` with the same
[response benchmarks](../cmd/perf/response_test.go) added. The runs
alternated which build went first. The first four cases include routing.
The remaining cases isolate response encoding with fixed inputs and a
writer that discards the body. Sizes describe the input string. The
128 KiB test measures repeated requests after the initial size hint.

| Case | ns/op before → after | B/op before → after | Allocations/op before → after |
| --- | ---: | ---: | ---: |
| Plain text control | 200.9 → 202.3 | 32 → 32 | 2 → 2 |
| JSON GET | 520 → 485 | 96 → 64 | 6 → 3 |
| JSON POST | 1,050 → 1,014 | 168 → 136 | 8 → 5 |
| HTML menu | 3,125 → 3,062 | 1,040 → 800 | 34 → 30 |
| JSON list of 20 products | 4,130 → 3,933 | 1,104 → 56 | 5 → 2 |
| JSON product pointer | 359.1 → 369.9 | 80 → 32 | 3 → 1 |
| JSON 16 KiB | 17,885 → 16,509 | 18,512 → 48 | 5 → 2 |
| JSON 128 KiB | 141,752 → 141,453 | 139,420 → 139,454 | 5 → 3 |
| HTML 16 KiB | 36,219 → 34,522 | 18,918 → 289 | 13 → 9 |

Run `make bench` for a quick check or repeat the response measurements.

```sh
go test -run '^$' -bench '^Benchmark(Workload|Response)$' -benchmem -benchtime=400ms -count=5 ./cmd/perf
```

The pointer case took about 3% longer despite fewer allocations. The
128 KiB case showed little change in bytes or time. B/op measures bytes
allocated per operation, excluding capacity already held in the pool.
It does not measure peak or retained memory.

### Loopback measurements

The same-host regression test against `97d8a66` used the settings in
[Regression checks](#regression-checks). Results include the HTTP client.

| Case | RPS before → after | p95 µs before → after | p99 µs before → after |
| --- | ---: | ---: | ---: |
| Plain text control | 45,596 → 45,529 | 344.1 → 342.1 | 706.2 → 673.0 |
| JSON GET | 41,494 → 44,929 | 376.2 → 339.7 | 728.2 → 732.8 |
| JSON POST | 42,458 → 43,295 | 378.2 → 392.4 | 734.2 → 764.4 |
| HTML menu | 40,236 → 39,437 | 381.2 → 391.3 | 779.4 → 784.0 |

GET throughput improved in this sample. HTML throughput fell about 2%
and POST p99 rose about 4%. The unchanged text control also shows
variation in tail latency. Repeat on dedicated hardware before drawing
conclusions about small differences.

To compare the optimized JSON endpoint to a plain net/http implementation
without downloading any modules, run the two-server test.

```sh
make perf PERF_ARGS="-compare-http -workers 8 -warmup 500 -requests 15000 -runs 10"
```

Both servers use a single parameterized route, the same response type,
`encoding/json/v2` and equivalent headers. The control marshals the
value directly using `json.Marshal`. Both handlers return HTTP 200.

| Server | RPS | p50 µs | p95 µs | p99 µs |
| --- | ---: | ---: | ---: | ---: |
| Shanraq | 46,232 | 148.8 | 305.6 | 685.5 |
| net/http | 44,291 | 156.2 | 319.1 | 702.9 |

The [ten rounds](../cmd/site/static/perf-net-http.json) overlap substantially.
Neither handler consistently won. Treat this as a comparison of two
implementations of this route on one host. The seven-server and
observer samples below predate the response optimization.

## Framework comparison

```sh
make perf-frameworks PERF_ARGS="-workers 8 -warmup 500 -requests 15000 -runs 7"
```

This optional command downloads pinned [comparison adapters](../scripts/perf/frameworks.go.tmpl)
in a temporary Go module. Allow disk space for compilation and the Go
module cache. The temporary module and binary are removed on exit.
The framework and the generated starter retain their standard-library-only
dependency graph. The optional commands need Bash and Go proxy access
unless their modules are already cached.

Every server registers a single parameterized GET route. The client checks
`/items/42` for HTTP 200 and `{"id":"42"}` with a JSON content type.
Shanraq uses its typed handler. Standard Go and Chi use `encoding/json/v2`.
Gin, Fiber, Echo, Goravel and Laravel Go use their own JSON helpers. Fiber runs its
native listener. Goravel uses the Gin driver with application-dependent
global middleware cleared and its route and response pipeline enabled.
Each case uses its own server. The comparison excludes application
logging, database work and the optional Shanraq monitor.

Local sample on Apple M2, macOS arm64, Go 1.27.5, GOMAXPROCS 8.
[All seven rounds](../cmd/site/static/perf-frameworks.json) use the settings above.

| Server | RPS ↑ | p50 µs ↓ | p95 µs ↓ | p99 µs ↓ |
| --- | ---: | ---: | ---: | ---: |
| net/http | 42,215 | 167.1 | 347.1 | 583.2 |
| Gin 1.12.0 | 41,389 | 166.8 | 370.9 | 642.1 |
| Chi 5.5.0 | 40,423 | 172.2 | 373.7 | 604.9 |
| Goravel 1.18.1 with Gin | 39,039 | 173.1 | 403.2 | 682.3 |
| Echo 5.5.0 | 38,721 | 174.2 | 398.3 | 645.5 |
| Shanraq | 37,876 | 169.2 | 431.9 | 751.1 |
| Fiber 3.7.0 | 35,749 | 158.5 | 337.1 | 610.0 |

These results are specific to this run. RPS varies from round to round
and rankings can change. A lower median latency can coexist with lower
throughput. Examine the tail and the per-round data before drawing conclusions.

## PostgreSQL

Run `make perf-postgres` as an unprivileged user with `initdb`, `pg_ctl`
and `psql` on PATH. The [script](../scripts/perf/postgres.sh) generates a
fresh project and a products resource with `shnrq`, applies the generated
migrations and loads 10,000 synthetic records into a private Unix-socket
cluster. Only the disposable application imports pgx v5.13.0. The connection
pool defaults to 32 maximum open and idle connections. The script stops the cluster and
removes its directory on exit.

The workload exercises the real generated read handlers, including SQL,
scanning and JSON encoding. It repeats a primary key lookup and a keyset
page of 20 rows on a warm database. Write contention and cold storage
require separate tests.

| PostgreSQL 16.10 sample | RPS | p50 µs | p95 µs | p99 µs |
| --- | ---: | ---: | ---: | ---: |
| Fetch one product | 38,604 | 174.4 | 409.5 | 649.5 |
| List 20 products | 27,593 | 233.2 | 588.0 | 840.9 |

[Database samples](../cmd/site/static/perf-postgres.json) used the default
settings. The [four Shanraq handler samples](../cmd/site/static/perf-handlers.json)
come from a separate same-host regression run. Do not compare throughput
between groups collected at different times.

### Inspect the pool and generated queries

```sh
make test-repositories
make bench-postgres
make perf-postgres PERF_ARGS="-connections 2 -workers 8 -requests 1000 -runs 3"
```

The HTTP harness accepts a pool limit from 1 through 64. It prints
connection counts, waits and cumulative wait time including warmup.
Non-default pool limits appear in the case names to avoid comparing
incompatible baselines. With eight workers the default run used eight
connections and recorded no waits. The shorter two-connection run
recorded 7,041 waits over 7,200 requests, including warmup. The right
budget depends on the application's concurrency and available database
capacity. See [pool configuration and metrics](postgres.md).

The [repository tests](../scripts/perf/postgres_test.go.tmpl) run on
the same fixture in a separate PostgreSQL cluster. They exercise cursor
boundaries, deleted records, transaction rollback, invalid input, pool
contention and context cancellation. The test log includes
`EXPLAIN (ANALYZE, BUFFERS)` for the generated list query. On this fixture
PostgreSQL scanned `products_pkey` for 20 rows after ID 9900 with three
shared buffer hits. Plans can vary with data distribution and statistics.

### Direct repository measurements

Local Apple M2, Go 1.27.5, PostgreSQL 16.10, pgx v5.13.0 and a single
connection over a Unix socket. Values are medians of five 300 ms benchmark
runs. The list comparison ran both implementations on a fresh fixture
before any write benchmarks. The original list used the generated scan
loop from `8bb8f75`. The optimized version reserves bounded capacity and
reuses the scan destinations for primitive fields. Both read the same
20 records after ID 9900.

| Operation | µs/op | B/op | Allocations/op |
| --- | ---: | ---: | ---: |
| Original list | 66.40 | 7,332 | 155 |
| Optimized list | 63.42 | 3,266 | 111 |
| 100 individual INSERTs | 2,354.79 | 62,633 | 1,218 |
| One 100-row INSERT | 357.56 | 75,909 | 250 |

Each insert iteration begins a transaction, writes 100 identical products
and rolls back. Both cases omit RETURNING. The batch took about one sixth
of the time and allocated 21% more bytes in Go. This measures client
allocations, driver work and round trips. It excludes durable commit
latency. Keep read benchmarks separate from repeated rolled-back writes,
which leave dead tuples until PostgreSQL reclaims them. The HTTP control
also varied substantially between runs. These data do not establish a
production throughput gain.

### Database and high-load engineering

Run `make perf-postgres-scale` to measure a generated products repository
directly against a disposable PostgreSQL cluster. GitHub CI publishes the
same report as the `postgres-scale` artifact. The test uses the same driver
and database setup as `make perf-postgres`. The framework remains independent
of the driver. No production database is involved.

The [raw samples](benchmarks/postgres-scale-macos.json) below come from
Apple M2, Go 1.27.5, PostgreSQL 16.10, eight Go execution slots and four
database connections. Each case starts with a fresh pool. Cold time includes
the first connection, statement execution and result validation. PostgreSQL
stays up and OS caches stay warm. Each warm series uses 64 warmups and
1,024 timed operations at the stated client count. Values are medians of
four rounds. The test alternates the two implementations in each pair.

- **Read** fetches the same 16 distinct records by primary key. Compare
  16 sequential `Get` calls with one `GetMany`. The test checks returned IDs
  and prices. The records are stable throughout.
- **Write** inserts 16 records in one committed transaction using separate
  statements or the existing `InsertBatch`. Neither variant returns rows.
  The test verifies committed counts. The table grows during the run.
- **Mixed** uses three `GetMany` reads for each increment of a shared row
  outside the read set. The first operation is an increment. The test
  verifies the final change. The gated case admits four operations with
  up to 32 waiting for at most two seconds. No rejection is allowed in
  this comparison. The test measures the complete wait plus execution
  time. Pool waits count only time spent waiting inside `database/sql`.

| Operation | Clients | First (ms) | Warm ops/s | p50 (ms) | p95 (ms) | p99 (ms) | Pool waits per series |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 16 reads | 1 | 7.10 | 1,488 | 0.65 | 0.88 | 1.09 | 0.0 |
| GetMany | 1 | 5.21 | 9,287 | 0.10 | 0.17 | 0.24 | 0.0 |
| 16 inserts | 1 | 4.36 | 1,169 | 0.71 | 1.33 | 2.97 | 0.0 |
| InsertBatch | 1 | 3.92 | 5,577 | 0.15 | 0.26 | 0.39 | 0.0 |
| Mixed | 1 | 3.41 | 14,224 | 0.07 | 0.09 | 0.13 | 0.0 |
| Mixed with gate | 1 | 3.79 | 14,159 | 0.07 | 0.09 | 0.12 | 0.0 |
| 16 reads | 8 | 5.64 | 3,189 | 1.97 | 3.99 | 8.23 | 16,287.0 |
| GetMany | 8 | 6.06 | 26,541 | 0.25 | 0.63 | 1.01 | 1,005.0 |
| 16 inserts | 8 | 7.24 | 3,097 | 2.16 | 4.87 | 6.83 | 1,000.0 |
| InsertBatch | 8 | 7.91 | 8,757 | 0.67 | 1.81 | 2.44 | 1,008.0 |
| Mixed | 8 | 4.96 | 25,713 | 0.26 | 0.65 | 0.97 | 1,005.0 |
| Mixed with gate | 8 | 5.43 | 24,184 | 0.31 | 0.47 | 0.59 | 0.0 |
| 16 reads | 32 | 7.42 | 2,924 | 9.89 | 17.40 | 25.02 | 16,339.5 |
| GetMany | 32 | 7.95 | 25,361 | 0.80 | 3.34 | 5.61 | 1,012.5 |
| 16 inserts | 32 | 8.73 | 2,368 | 8.28 | 38.07 | 58.87 | 1,014.0 |
| InsertBatch | 32 | 7.23 | 8,049 | 2.64 | 9.85 | 14.12 | 1,017.0 |
| Mixed | 32 | 6.39 | 19,600 | 1.04 | 4.47 | 7.00 | 1,011.0 |
| Mixed with gate | 32 | 8.98 | 21,113 | 1.42 | 2.21 | 3.00 | 0.0 |

At 32 clients the batch read served 8.7 times as many 16-record lookups
per second. Batch inserts served 3.4 times as many 16-row transactions.
These comparisons measure different query patterns on the same build.
They do not estimate a framework-wide speedup over an earlier release.

At 32 clients the gate reduced mixed p99 from 7.00 to 3.00 ms while p50
rose from 1.04 to 1.42 ms. At eight clients throughput fell by 5.9% with
the gate. A zero pool wait count means the queue moved ahead of the pool.
Use the [admission guide](postgres.md#bound-outstanding-work) to decide
whether bounding the queue is appropriate for your workload. Four rounds
on one laptop are a small sample, especially for cold connections.

For SQL construction alone, run
`go test -run '^$' -bench '^BenchmarkBatchValues$' -benchtime=400ms -count=5 ./postgres`.
For the parent implementation at `3134f6f`, copy the benchmark into its
test file. For 100 rows of three columns, median time fell from 4.18 to
3.87 µs. The buffered implementation allocated 1,792 bytes in one allocation
per call, down from 4,096 bytes in two. See the
[placeholder benchmark samples](benchmarks/postgres-values-macos.txt).

## CPU and memory profiles

Use `make perf-profile-http` for [the default HTTP path](benchmarks/profile-http.md).
The summaries separate the in-memory handler and HTTP/1.1 connection stacks.
The following commands profile the wider set of standalone handlers.

```sh
make perf-profile
go tool pprof -tags bin/perf/handlers.test bin/perf/cpu.pprof
go tool pprof -top -tagfocus=scenario=decode bin/perf/handlers.test bin/perf/cpu.pprof
go tool pprof -top -alloc_space bin/perf/handlers.test bin/perf/memory.pprof
```

The [server benchmarks](../cmd/perf/perf_test.go) exercise plain text,
typed JSON, strict JSON input with a typed response and an escaped HTML
template. CPU labels identify each scenario. Memory profiles sample
allocations across the process. Inspect `cpu.txt` and `allocations.txt`
for the top contributors. Allocation volume differs from live heap size.
Use `-inuse_space` to investigate retained memory. Keep profiles local.

In an earlier run before the response changes, `io.ReadAll` accounted for about 34% of sampled
allocated bytes across the mixed benchmark. Switching to bounded streaming
JSON decoding and fast handling of the exact `application/json` media type
reduced the small POST benchmark from 729 to 168 B/op, 10 to 8 allocations
and 1,124 to 1,057 ns/op (medians of five runs). The separate HTTP
comparison with commit `27aeb89` measured 49,463 RPS before and 47,041
after. The memory reduction did not establish a network throughput gain.

## In-process observer benchmarks

Run `make bench` or `go test -run '^$' -bench '^BenchmarkHTTP$' -benchmem -count=5 ./observe`. Both commands use only Shanraq and the standard library. CI runs
`make bench` and records the results in the job log. Shared runner timing
does not gate releases.

The optional [comparison script](../scripts/compare-http.sh) builds a
temporary module with Chi v5.5.0 and Echo v5.5.0. It uses the Go module
cache and needs network access on a cold cache. It removes the temporary
module on exit. Neither library enters the framework module or generated
applications. Use `bash scripts/compare-http.sh -benchtime=3s` for longer
samples.

### Reference measurement

Local Apple M2, macOS arm64, Go 1.27.5. Values below are medians of five
runs for each case, measured without the race detector. Lower is better.
The [harness](../observe/benchmark_test.go) sends `GET /items/42` through a
parameterized route returning `{"id":"42"}`. Before timing, it checks the
status, JSON body ignoring surrounding whitespace, JSON content type and
the nosniff header. Each iteration resets the request and clears response
headers. The writer discards body bytes. Router construction, network I/O,
TLS, database work and concurrent load are outside the measurement.

| Handler | Bare ns/op | With observe.HTTP ns/op | Bare B/op | Bare allocs/op |
| --- | ---: | ---: | ---: | ---: |
| Standard net/http | 507.0 | 1330 | 96 | 6 |
| Shanraq | 505.9 | 1333 | 96 | 6 |
| Chi | 702.1 | 1552 | 784 | 9 |
| Echo | 600.5 | 1401 | 64 | 4 |

The [comparison](../scripts/compare_http_test.go.tmpl) uses the same
`encoding/json/v2` and canonical headers for the standard handler, Shanraq
and Chi. Echo uses its native JSON helper. The second column of timings
applies the same Shanraq monitor with access logging off to every handler.
Shanraq and the standard handler are effectively tied. Shanraq took less
time than Chi and Echo on this route. Echo used fewer bytes and allocations.
These results describe one small response and do not establish a general
ranking or production throughput.

### Browser protection overhead

The `Protected` benchmark wraps the same JSON handler with
[`security.Protect`](security.md). A local Apple M2 run with Go 1.27.5
measured 463.1 ns/op and 64 B/op bare versus 705.6 ns/op and 160 B/op
protected, with three and four allocations respectively. These are
medians over five 350 ms samples. The GET case measures header setup
and middleware dispatch. It excludes network I/O and write-origin checks.

### Cost of observability

A separate five-run sample isolates instrumentation on Shanraq's handler.

| Mode | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| Bare | 510.6 | 96 | 6 |
| Measure | 729.8 | 144 | 7 |
| HTTP with request ID | 1335 | 584 | 12 |
| HTTP with JSON access logging | 2945 | 744 | 13 |

The last case encodes a structured event to `io.Discard`. File, console
and network sinks add their own latency. Use these numbers to choose what
to measure and run a separate load test against your application's actual
request mix before sizing a deployment.

## Real-time delivery

```sh
make test-realtime
make test-realtime REALTIME_CLIENTS=512
make bench-realtime
```

The [real-time test](../realtime/http_test.go) opens 128 simultaneous
loopback connections by default, alternating WebSocket and SSE. It verifies
the admission limit, delivers 20 sequential updates to every client, checks
each ID and value, and waits for all handlers to exit. The reported duration
covers publication and reading all messages. Connection setup and shutdown
are outside this interval. Increase file descriptor limits when necessary.
Each connection consumes a descriptor at both ends of the test.

The benchmark publishes to 1, 100 and 1000 in-memory subscribers and drains
their queues in the same iteration. It measures encoding, dispatch and
dequeue overhead. Network latency, TLS, proxy behavior and application
authorization costs require a separate deployment-specific measurement.
