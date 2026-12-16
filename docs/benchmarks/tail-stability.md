# Tail latency under fixed-rate JSON load

16 December 2026 · Apple M2 · macOS arm64 · Go 1.27.5

## Workload

The default Shanraq server returned one JSON string on `GET /data`.
The body contained 65,534 ASCII characters and two quotes. This is the
upper boundary for reuse of a response buffer. The handler ran with
production host validation, response policy, monitoring and request IDs.
Each transfer checked status, length, JSON media type, request ID presence,
the nosniff header and every byte of the body.

Server and generator ran in separate processes on one machine, each
with GOMAXPROCS=4. The client scheduled 4,000 HTTP/1.1 requests per second
over 32 persistent loopback connections. Each process pair started fresh.
The first response time excludes TCP connect. A five-second warmup preceded
three measured five-second windows. A busy worker misses its slot. Missed
requests count separately and do not enter the latency distribution.

Run `make perf-tail-stability` on b45ff68 and on the revision that added
this report. Save `bin/perf/tail-stability.json` after each run. The order
was before, after, after, before, before, after. The two binaries used the
same timed workload. The final CLI also rejects a remote destination for
this local-only workload and labels its JSON output in the console summary.

## Implementation

For an endpoint returning the built-in Go string type, Shanraq selects
a string encoder at registration and quotes directly into pooled scratch
space. Oversized inputs and invalid UTF-8 go through `encoding/json/v2`.
The writer discards buffers whose capacity exceeds 64 KiB, including
strings expanded by escaping. Responses stay private until encoding
succeeds. Custom types keep their own encoders.

## Results

Each cell gives minimum / median / maximum. The cold sample contains
three starts per build. Warm rows summarize nine windows per build.
RTT runs from the start of a transfer until its verified response.
Scheduled latency also includes generator delay. The percentiles describe
individual windows. Pooling all requests would give a different statistic.

| Metric | Before | After |
| --- | ---: | ---: |
| Cold TCP connect, µs | 175 / 197 / 599 | 185 / 267 / 491 |
| First response after connect, µs | 347 / 422 / 2,377 | 346 / 355 / 806 |
| Warm RTT p99, µs | 286 / 332 / 438 | 188 / 254 / 345 |
| Warm RTT p99.9, ms | 0.35 / 18.82 / 19.49 | 0.32 / 5.23 / 16.89 |
| Scheduled p99, µs | 310 / 385 / 736 | 211 / 326 / 606 |
| Scheduled p99.9, ms | 0.41 / 21.60 / 25.74 | 0.37 / 8.49 / 21.29 |
| Server bytes allocated per verified response | 72,043 / 72,098 / 72,183 | 4,156 / 4,165 / 4,187 |
| GC cycles per window | 655 / 661 / 672 | 36 / 37 / 37 |
| Missed starts per window | 0 / 58 / 175 | 0 / 25 / 78 |

Of 180,000 scheduled starts per build, 179,413 and 179,760 completed
and passed validation. Missed starts dropped from 587 to 240. Median
window RTT p99 fell from 332.33 to 254.38 µs (23.5%). The median p99
within each of the three runs improved. The strongest repeatable effect
was the reduction in allocated bytes per response (94.2%). This metric
includes server activity between samples. It is independent of retained
heap size.

[Final window data](tail-stability-m2.csv) and
[earlier pilot](tail-stability-pilot-m2.csv) include warmup as window zero.
The pilot used an intermediate encoder with one extra allocation. Its
median window RTT p99 also improved (300 to 209 µs), but its worst
p99.9 increased from 23.77 to 28.29 ms. The final build still had
outliers and missed starts. Host scheduling affects both processes.
This short test cannot establish a production latency guarantee, sustained
capacity or a speedup for unrelated payloads, databases or TLS.

For a longer soak, run `make perf-tail-stability PERF_ARGS="-windows 60"`.
To isolate encoding, run
`go test -run '^$' -bench 'BenchmarkResponse/JSON64K' -benchmem ./cmd/perf`.
The final handler used 32 B and one allocation per call across three
300 ms samples with a reusable response sink. `make perf-allocations`
guards this allocation budget.
