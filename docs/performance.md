# Performance engineering

Measure the smallest realistic operation before changing a hot path. Check
correctness, time and allocations together. Inspect distributions across
multiple runs before attributing changes to a specific optimization.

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
| `make perf-frameworks` | Compare seven servers on one parameterized JSON route | `frameworks.json` |
| `make perf-postgres` | Exercise generated HTTP handlers against a temporary PostgreSQL database | `postgres.json` |
| `make perf-profile` | Profile the four server handlers in isolation | CPU and memory profiles, binary and text summaries |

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
case, eight workers and 500 warmup requests. The default 50% threshold
aims to catch large regressions on noisy shared runners. Inspect both sets
of medians in the job log and rerun warnings on dedicated hardware.

```sh
PERF_BASE=HEAD PERF_TOLERANCE=25 make perf-ci
```

The example compares uncommitted edits against HEAD. Git history for the
chosen reference is required. The CI workflow checks out two commits.
The comparison job uses the standard library and does not download drivers.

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
Gin, Fiber, Echo and Goravel use their own JSON helpers. Fiber runs its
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
pool has a maximum of 32 connections. The script stops the cluster and
removes its directory on exit.

The workload exercises the real generated read handlers, including SQL,
scanning and JSON encoding. It repeats a primary key lookup and a keyset
page of 20 rows on a warm database. Write contention and cold storage
require separate tests.

| PostgreSQL 16.10 sample | RPS | p50 µs | p95 µs | p99 µs |
| --- | ---: | ---: | ---: | ---: |
| Fetch one product | 37,867 | 178.4 | 411.7 | 649.8 |
| List 20 products | 23,100 | 265.4 | 731.0 | 899.2 |

[Database samples](../cmd/site/static/perf-postgres.json) used the default
settings. The [four Shanraq handler samples](../cmd/site/static/perf-handlers.json)
come from a separate same-host regression run. Do not compare throughput
between groups collected at different times.

## CPU and memory profiles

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

In the reference run, `io.ReadAll` accounted for about 34% of sampled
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
