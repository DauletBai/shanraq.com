# Cold start and response latency

17 December 2026 · Apple M2 · macOS arm64 · Go 1.27.5 · GOMAXPROCS=2

The default Shanraq server returned the first verified response sooner
than Fiber on both routes in this local sample. Warm throughput was
12–13% lower, and warm p99 was higher. Launch through the first response
was close, with a different leader on each route. These results describe
a development build on loopback.

## First request and warm throughput

Three runs of seven rounds per route and server. The table uses the
median of 21 untraced starts and 21 warm batches at eight clients.
Throughput shows minimum / median / maximum. The p99 column is the median
of the per-batch p99 values. Each batch has 500 warmup and 10,000 timed
requests. The [raw measurements](cold-fiber-m2.json) include one client too.

| Route | Server | First µs | Launch to response ms | Warm requests/s | Warm p99 µs | Server B/req | Allocations/req |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `/items/42` | Shanraq | 329.1 | 7.583 | 69,257 / 78,285 / 80,088 | 377.8 | 2,274 | 20.01 |
| `/items/42` | Fiber 3.7.0 | 350.3 | 7.541 | 70,741 / 89,037 / 90,988 | 322.8 | 49 | 3.00 |
| `/items/42` | `readhttp.Server` | 322.1 | 7.488 | 73,384 / 88,944 / 91,816 | 332.3 | 921 | 5.03 |
| `/items` | Shanraq | 318.3 | 7.557 | 73,594 / 76,978 / 78,351 | 375.3 | 2,258 | 19.01 |
| `/items` | Fiber 3.7.0 | 380.7 | 7.618 | 77,200 / 88,301 / 90,316 | 325.0 | 289 | 3.00 |
| `/items` | `readhttp.Server` | 311.5 | 7.530 | 74,893 / 88,239 / 91,713 | 331.7 | 897 | 4.03 |

The same Shanraq mux on the experimental `readhttp.Server` came within
0.2% of Fiber on median throughput. This server only handles bounded
GET and HEAD requests behind a trusted local reverse proxy.
Keep its measurements separate from the default `net/http` server.
The transport changes both the memory profile and throughput. These
measurements alone cannot assign a time cost to individual allocations.

## Where the first response spends time

Each round also starts four separate processes for client-side tracing.
The following medians use 84 probes per route and server. Do not sum
them to reconstruct an untraced sample.

| Route | Server | Startup µs | Connection µs | Connection to first byte µs | Remaining read and validation µs |
| --- | --- | ---: | ---: | ---: | ---: |
| `/items/42` | Shanraq | 7,597 | 174 | 128 | 33 |
| `/items/42` | Fiber | 7,469 | 177 | 166 | 36 |
| `/items` | Shanraq | 7,501 | 171 | 124 | 33 |
| `/items` | Fiber | 7,663 | 180 | 181 | 36 |

Startup runs from process launch until just before the client issues the
request. It includes common binary initialization, route setup, listener
creation and interprocess coordination. Connection includes request setup
through `GotConn`. The next interval ends at `GotFirstResponseByte` and
includes sending the request, server work and network I/O. The client
then reads and checks status, media type and body. The first request
includes all three client intervals. Launch to response also includes
startup. In the untraced Shanraq samples, the median share of launch
time spent before the first request was 95.6% for the lookup and 95.8%
for the list. Neither test flushes the OS file cache or measures a
production deployment with TLS, a proxy or a database.

## JSON route construction

Registration now shares immutable field descriptions across handlers
returning a record, a pointer or a slice of the same record type.
Each handler retains its own response state. The first use of each
supported model pays the discovery and cache insertion cost. Metadata
stays in memory for the process lifetime. Requests do no cache lookups.

Six samples per build, before / after / after / before repeated three
times, 180 ms per benchmark. Both binaries use the same long-string
encoder. These in-process loops reuse type information after the first
iteration. A fresh mux includes construction and one in-memory request.

| Operation | Median ns/op before → after | Allocations/op before → after |
| --- | ---: | ---: |
| Re-register a four-field JSON handler | 914.95 → 102.9 | 12 → 5 |
| Build the two-route mux | 3,878 → 3,451.5 | 40 → 36 |
| Fresh mux and lookup | 4,090 → 3,718.5 | 42 → 38 |
| Fresh mux and list | 4,531 → 4,145 | 41 → 37 |
| Warm lookup | 278 → 277.85 | 2 → 2 |
| Warm list | 706.35 → 705.2 | 1 → 1 |

[Registration samples](cold-registration-m2.txt) show why the reduction
in registration time does not predict the first response of a new
process. The tests exercise different amounts of work.

## Check against fixed references

The [chart reference](../../cmd/site/static/benchmarks-current.json) for
this experiment was `5cc7979`. We rebuilt that revision and the
`bfc0024-dirty` working tree with the same benchmark driver on the
same machine. Server and route order rotate. Each route has 192 fresh
starts and 24 warm batches per server at each client count across three
runs. Only compare numbers within a series. The paired and Fiber tests
use different binaries.

| Route | Median first µs, reference → current | Median warm requests/s, reference → current | Change at 8 clients | Faster warm rounds | Median warm p99 µs, reference → current |
| --- | ---: | ---: | ---: | ---: | ---: |
| `/items/42` | 335.1 → 327.9 | 78,895 → 79,315 | +0.53% | 15/24 | 353.7 → 353.7 |
| `/items` | 330.4 → 329.0 | 77,577 → 76,852 | −0.93% | 9/24 | 354.6 → 357.2 |

The [three paired runs](cold-history-m2.json) show no consistent
throughput gain. The list was slower by 3.18%, 0.45% and 0.88% when
comparing the medians within each run. Keep this route under observation.
In a [separate comparison with bfc0024](cold-head-m2.json), 64 starts
and eight warm batches per case yielded first response medians of
331.5 → 330.9 µs and 324.3 → 322.6 µs. Warm rates changed by −0.65%
and +0.28%. This does not establish a process startup improvement.

The [monitored handler](profile-http.md) previously took 35% less time
in isolation. HTTP throughput in that experiment changed by 1.37–2.09%.
The two routes here omit the monitor. They also contain only one- or
two-character IDs, so the [long-string optimization](extreme-tail.md)
does not apply. Report each change against the workload it actually
affects. For a framework throughput claim, repeat the paired runs and
the Fiber comparison with the default server and check p99 as well.

## Reproduce

```sh
make perf-cold
PERF_BASE=5cc7979 make perf-pair
cp bin/perf/pair.json bin/perf/pair-5cc7979.json
PERF_BASE=bfc0024 make perf-pair
```

The paired runs work offline. Each overwrites `bin/perf/pair.json`.
The diagnostic builds Fiber in a temporary Go module and writes
`bin/perf/cold.json`. It permits a working tree marked `-dirty`.
Use a clean checkout and `make perf-fiber` for a release comparison.
To repeat the shorter in-process measurements use
`go test -run '^$' -bench '^BenchmarkJSON(Registration|Stages)$' -benchmem -benchtime=180ms -cpu=2 -count=6 ./cmd/perf`.
