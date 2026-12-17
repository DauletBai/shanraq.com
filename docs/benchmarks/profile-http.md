# CPU and allocation profiles for a monitored JSON lookup

16 December 2026 · Go 1.27.5 · Apple M2 · darwin/arm64 · four Go processors

The default Shanraq server handled `GET /items/42` with a fresh request
ID, metrics, panic recovery, browser policy and a typed JSON response.
The largest improvement was in the handler. End-to-end throughput changed
much less, and latency did not improve consistently.

This report describes the 16 December implementation. The
[17 December transport measurements](production-transport.md) cover
the subsequent changes to ID storage and request contexts.

## What changed

- The monitor reads 832 bytes from `crypto/rand` per batch of 32 request
  IDs. Each of the 26 characters uses five bits from a separate byte.
  A caller takes exclusive ownership of the batch, copies its ID to a
  string and clears the consumed slot before returning the batch to a
  pool. A cold or discarded batch incurs a refill. IDs are for correlation.
- When the monitor wraps the policy directly, both allocate their header
  storage together. Each field still owns an independent slice with a
  capacity of one. A fresh header map or a map with only the request ID
  needs no per-field lookups. Existing policies retain explicit values.
  A wrapper between these two handlers keeps its normal dispatch path.
- The request copy from `WithContext` remains. Changing the caller's
  request in place or recycling a context retained by an application
  would change the lifecycle contract.

## Handler measurements

Each row reports six unprofiled 400 ms samples. The in-memory handler
uses an allowed host. A recorder verifies the response before timing.
The timed loop copies the base request and clears a reusable header map.
It excludes socket operations and HTTP parsing.

| Route | Before ns/op, min / median / max | After ns/op, min / median / max | Median change | Allocations/op | Bytes/op |
| --- | ---: | ---: | ---: | ---: | ---: |
| JSON | 804.9 / 826.2 / 858.4 | 515.0 / 537.0 / 546.4 | −35.0% | 5 → 4 | 560 → 560 |
| GetJSON | 806.4 / 820.45 / 824.6 | 515.4 / 527.55 / 543.1 | −35.7% | 5 → 4 | 560 → 560 |

## HTTP/1.1 over loopback

Each sample starts with a single cold connection to an already listening
server. Cold includes the first validated response. A separate pool
warms up once per client and then sends 16,384 requests with one outstanding
per client. The shared client and server use `shanraq.NewServer` with
`shanraq.Handler`, GetJSON and the default configuration. This workload
omits host allowlisting, TLS, access logs and database calls. The client
checks status, JSON media type and response body.

| Clients | Warm requests/s before, min / median / max | Warm requests/s after, min / median / max | Change | Median cold µs, before → after | Median warm p99 µs, before → after |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 22,036 / 22,101.5 / 22,222 | 21,672 / 22,404.5 / 22,438 | +1.37% | 294.3 → 294.45 | 80.4 → 81.31 |
| 32 | 95,121 / 106,394.5 / 109,695 | 107,042 / 107,978 / 112,240 | +1.49% | 146.6 → 140.05 | 954 → 959.65 |
| 128 | 97,209 / 109,453.5 / 110,171 | 108,978 / 111,739 / 112,594 | +2.09% | 143.4 → 157.45 | 2,905.5 → 2,876.5 |

Throughput ranges overlap in every row. Cold connection time increased
9.8% in the 128-client case, which still times just one initial request.
Each p99 is the median of six per-batch percentiles. Short local samples
cannot establish a production speedup or a ranking against other servers.

A separate 650 ms warm TCP benchmark with four workers uses JSON, an
explicit production host list and a client that checks request IDs and
policy headers. Its median rate went from 91,550 to 92,710 requests/s.
The combined client and server recorded 50 → 49 allocations and
5,048 → 5,049 bytes per operation.

## Reading the profiles

The two profiled workloads ran separately from the timing pairs. The
percentages below use samples matching each workload's stack filter.
Cumulative CPU shares include callees and can overlap. Sampled allocation
volume measures bytes allocated over time, separate from retained heap.

| Workload and frame | Measure | Before | After |
| --- | --- | ---: | ---: |
| Handler · request ID generation | Cumulative CPU | 30.77% | 7.41% |
| Handler · policy defaults | Cumulative CPU | 14.42% | 11.11% |
| Handler · Request.WithContext | Allocated bytes | 56.70% | 57.29% |
| TCP · internal/poll FD.Write | Cumulative CPU | 59.11% | 56.38% |
| TCP · internal/poll FD.Read | Cumulative CPU | 28.57% | 31.38% |
| TCP · Header.Clone | Allocated bytes | 18.83% | 18.65% |

The socket read and write stacks dominate this macOS TCP sample. Their
CPU shares do not represent wall-clock latency. The TCP filter includes
HTTP/1.1 connection goroutines and excludes most client work, independent
runtime threads and background garbage collection.

## Repeat the measurements

```sh
make perf-profile-http
make perf-allocations
go test -run '^$' -bench '^BenchmarkUnifiedHandler$' -cpu=4 -benchtime=400ms -count=6 ./cmd/perf
go test -run '^$' -bench '^BenchmarkUnifiedHTTP$' -cpu=4 -benchtime=16384x -count=6 ./cmd/perf
go test -run '^$' -bench '^BenchmarkProductionHTTP$/^Standard$/^Warm$' -cpu=4 -benchtime=650ms -count=6 ./cmd/perf
```

The [profile script](../../scripts/perf/profile-http.sh) writes the test
binary and two directories under `bin/perf/http-profile/`. Each contains
CPU and allocation profiles, flat and cumulative CPU reports, allocated
bytes and object counts. Raw profiles include the entire process. The
text summaries filter on `BenchmarkUnifiedHandler` for the handler and
`net/http.(*conn).serve` for TCP. Keep binaries and profiles local.

[Raw pairs and selected pprof rows](profile-http-m2.txt) preserve execution
order. Both snapshots used the local tree based on `7a1f165` with the
previous unified HTTP work. The baseline was taken immediately before
this change. The first build alternated across six pairs. Each workload
ran in a fresh process. For an equivalent comparison, compile one test
binary per snapshot with `go test -c -o http.test ./cmd/perf` and alternate
the two builds with one sample per invocation.
