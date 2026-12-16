# Request allocation and lifetime

16 December 2026 · Apple M2 · darwin/arm64 · Go 1.27.5 · 8 Go processors

The experimental Read HTTP/1.1 server allocated 24 fewer bytes per JSON
request on a busy connection. The standard server and public APIs did
not change. Both local builds started from the same working tree at
`7a1f165`, including the earlier response buffer changes. The baseline
used the original `readhttp/{headers,lifetime,server}.go` files.

## In-memory replay

Each build ran five times in alternating pairs, starting with the baseline.
Times show the minimum, median and maximum in nanoseconds per operation.
Bytes per operation were consistent across the five samples.

| Operation | Before, ns | After, ns | Before, B | After, B |
| --- | ---: | ---: | ---: | ---: |
| JSON | 456.5 / 471.7 / 478.6 | 459.4 / 467.3 / 531.1 | 944 | 920 |
| Check Err | 464.7 / 476.8 / 479.1 | 467.0 / 468.3 / 474.7 | 944 | 920 |
| Observe Done | 609.8 / 626.4 / 648.9 | 611.6 / 623.1 / 633.3 | 1,124 | 1,124 |
| Derive a child | 767.4 / 813.6 / 852.2 | 773.7 / 791.2 / 793.9 | 1,476 | 1,476 |
| Build a simple request | 167.8 / 173.2 / 192.0 | 165.6 / 170.3 / 173.4 | 896 | 896 |
| Build an escaped request | 264.8 / 271.5 / 311.4 | 257.4 / 257.7 / 269.6 | 960 | 928 |

The first four rows include parsing, routing, JSON, cancellation and
response framing. The last two isolate request construction after a
successful scan with two public headers. The escaped target
`/items/a%2Fb` still goes through `url.ParseRequestURI`. Both paths now
reserve space for zero, two or four header values as needed. Each request
owns its URL, header map and mutable slices. The two savings measure
different workloads and cannot be added together.

### Why the allocation count still reads five

On this machine one 256-byte block now holds 32 single-use scope pointers
instead of eight larger scopes. A shared state object costs one allocation
per connection, so shorter connections benefit less. No request object
returns to a pool. A handler can retain its request after it returns.

The separate allocation test averages ten connections of 1,024 requests
each, including setup. JSON and Err fell from 5.149 to 5.057 allocations
per request. Done rose from 8.043 to 8.157 because publishing the first
private cancellation state takes an extra allocation. The next seven
requests then use standard cancellable contexts directly. The lifecycle
benchmark reports whole allocations and hides both fractional changes.

## Local TCP check

Each run started a fresh server and a separate generator on IPv4 loopback.
The generator alternated IDs 42 and 73, verifying status, content type and
JSON. First response time excludes TCP connection setup. After five seconds
of warmup, two five-second windows scheduled 200,000 starts per run across
128 persistent connections. RTT p99 is the median of the two window p99s.
Bytes and objects are server allocation totals divided by verified replies.

| Run | First, µs | Verified | Missed starts | RTT p99, µs | B/reply | Objects/reply | GC cycles |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Before 1 | 604.8 | 199,879 | 121 | 111.52 | 944.88 | 5.126 | 100 |
| After 1 | 468.8 | 199,074 | 926 | 101.88 | 920.59 | 5.024 | 96 |
| After 2 | 135.0 | 199,694 | 306 | 53.52 | 920.89 | 5.028 | 96 |
| Before 2 | 1,891.8 | 200,000 | 0 | 95.23 | 944.97 | 5.127 | 100 |

The generator skipped more scheduled starts in both candidate runs.
Missed starts count work the generator did not send. They are separate
from response validation failures. These short, fixed-rate runs support
the memory result. They do not establish a throughput or latency gain.

## Reproduce

Run these commands in each checkout with the same benchmark files.
Repeat the benchmark five times per build and the TCP check twice,
using a distinct output path for each report.

```sh
go test ./readhttp -run '^$' -bench '^BenchmarkRequest(Lifecycle|Target)$' -benchmem -benchtime=300ms
go test -tags alloccheck -count=1 -v -run '^TestLifecycleAllocationBudget$' ./readhttp
go run ./cmd/perf/soak -json -rate 20000 -workers 128 -windows 2 -out run.json
```

Use the original allocation limits when testing the baseline. The new
5.10 limit is intentionally tighter than the old measurement.
