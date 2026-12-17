# HTTP engine measurements on Apple M2

17 December 2026 · macOS arm64 · Go 1.27.5 · AC power · Low Power Mode off

These two paired experiments test different questions. They share the
[bounded route adapter](../../scripts/perf/pair_bounded.go.tmpl) and use
the production monitor, IDs and host checks. Each arrow goes from the
reference to the candidate. Each pair covers three sets of eight rounds,
rotating order, with two Go execution slots per process. Each warm round
uses 500 warmup requests and 10,000 measured requests over persistent
connections. The p99 columns summarize 24 individual round percentiles.
The [raw data](native-vii-m2.json) also includes cold starts and the exact
local diff used only for the second experiment. The published
[eight-server ranking](../performance.md#mixed-http-transport) uses a
separate 36-round run.

## Does reusing a reader improve the server?

[Before](https://github.com/DauletBai/shanraq.com/tree/b3fcb4c19b88b91e5e63b3f962b4e5e6919f0f6c) →
[after](https://github.com/DauletBai/shanraq.com/tree/e5e59edceb3df5acbb533837de86b817bba25cc9). In the
second build, the worker can reuse the input reader after clearing the
buffer and dropping the socket reference. Transferring the connection
to Go also transfers ownership of its bytes and prevents this reuse.

| Clients | GET | Median req/s | Median p99 (ms) | Worst p99 (ms) |
| ---: | --- | ---: | ---: | ---: |
| 1 | `/items/42` | 29,770 → 29,227 | 0.066 → 0.077 | 0.113 → 0.104 |
| 1 | `/items` | 29,472 → 29,275 | 0.068 → 0.065 | 0.113 → 0.102 |
| 8 | `/items/42` | 124,127 → 120,147 | 0.264 → 0.272 | 0.298 → 0.331 |
| 8 | `/items` | 121,833 → 123,696 | 0.271 → 0.267 | 0.343 → 0.351 |
| 32 | `/items/42` | 127,234 → 122,871 | 0.827 → 0.847 | 1.218 → 2.200 |
| 32 | `/items` | 124,524 → 126,976 | 0.815 → 0.807 | 4.644 → 1.152 |
| 128 | `/items/42` | 114,387 → 110,407 | 2.469 → 2.503 | 3.759 → 25.438 |
| 128 | `/items` | 113,595 → 112,086 | 2.390 → 2.400 | 11.291 → 3.367 |

At 128 clients the median p99 rose slightly on both routes. The slowest
round improved for the list and regressed for the single item. The paired
data supports a memory reduction for short connections in replay tests.
It does not establish an overall throughput or tail latency improvement.

### Allocated memory in a connection replay

Six runs per revision, alternating which binary ran first, with
`-cpu=4 -benchtime=320ms`. Both binaries use the same replay harness
from the candidate. Each burst covers a full simulated connection.
The concurrent test counts one request on a persistent connection.
The table reports medians. These figures exclude kernel and network I/O.

| Benchmark | Bytes per operation | Allocations per operation |
| --- | ---: | ---: |
| `NativeBurst/1` | 8,218 → 4,025 | 31 → 29 |
| `NativeBurst/4` | 8,511 → 4,317 | 37 → 35 |
| `NativeBurst/128` | 19,304 → 15,112.5 | 292 → 290 |
| `NativeConcurrent` | 96 → 96 | 2 → 2 |

## What does the waiting standard server cost?

The reference uses the unmodified mixed server at `e5e59edc`. A local
diagnostic build of the same revision closes its private listener instead
of starting the goroutine that waits in `http.Server.Serve`. Only eligible
reads can complete. Both sides still use `http.ReadRequest` and the Go mux.
The `-dirty` suffix in the raw data identifies this isolated change.

| Clients | GET | Median req/s | Median p99 (ms) | Worst p99 (ms) |
| ---: | --- | ---: | ---: | ---: |
| 1 | `/items/42` | 29,832 → 29,760 | 0.064 → 0.063 | 0.071 → 0.098 |
| 1 | `/items` | 29,415 → 29,178 | 0.064 → 0.064 | 0.099 → 0.091 |
| 8 | `/items/42` | 125,065 → 125,710 | 0.262 → 0.263 | 0.312 → 0.315 |
| 8 | `/items` | 125,009 → 124,602 | 0.263 → 0.263 | 0.383 → 0.285 |
| 32 | `/items/42` | 131,173 → 131,275 | 0.777 → 0.782 | 3.809 → 0.959 |
| 32 | `/items` | 131,124 → 130,403 | 0.772 → 0.771 | 2.555 → 3.086 |
| 128 | `/items/42` | 115,473 → 115,964 | 2.321 → 2.326 | 5.868 → 3.086 |
| 128 | `/items` | 114,839 → 115,256 | 2.455 → 2.351 | 5.338 → 2.968 |

Across eight route and client combinations the median throughput change
ranged from −0.81% to +0.52%. At 128 clients the list p99 median fell by
about 4.2% while the single-item median rose by about 0.2%. The direction
varied with the workload. Disabling the waiting server produced no
consistent throughput advantage for these reads.

Disabling the listener removes the handoff for writes, credentialed
requests and ordinary handlers. It is an experiment only. The distributed
code keeps the handoff. `HTTP_NATIVE=0` does the opposite and serves the
entire application through the standard server.

## Reproduce the tests

Check out `e5e59edc` and run
`PERF_BASE=b3fcb4c1 make perf-bounded-pair` three times. Save
`bin/perf/bounded-pair.json` after each set. For the diagnostic only,
apply the `standby_diff` field from the raw data in a separate disposable
checkout and repeat with `PERF_BASE=e5e59edc`. Use loopback only and
discard that checkout after measuring. To reproduce the allocation
comparison, append the candidate’s `BenchmarkNativeBurst` function from
`readhttp/native_test.go` to the same file in a disposable reference tree and run the following in both trees.

```sh
go test -run '^$' -bench '^BenchmarkNative(Burst|Concurrent)$' -benchmem -cpu=4 -benchtime=320ms -count=6 ./readhttp
```
