# JetHTTP CRUD baseline · 22 December 2026

Use these two runs as separate references for future comparisons at 8 and
128 active connections. Both used the same Apple M2 with 8 GB RAM on
battery power, Docker Desktop, Linux arm64 and Go 1.27.5. Small differences
can reflect host scheduling. These four-round medians describe one machine.
For example, JetHTTP with batching off cleared 60,000 ops/s in only two
of the four PostgreSQL rounds at 128 connections.

CPU, allocated bytes and GET p99 describe **128 connections**. CPU and
allocations cover the HTTP process including pgx when present, excluding the
database server. Each is the median of four equal-weight method averages.
GET p99 is the median of the four GET percentiles. The CSV files include
p50, p95, p99 and p99.9 for every method and concurrency level.

## In memory

Server | 128 connections | 8 conn. ops/s | CPU µs/op | B/op | GET p99 ms
--- | ---: | ---: | ---: | ---: | ---:
Shanraq JetHTTP | 387,041 ops/s | 142,874 | 4.76 | 216 | 0.965
Shanraq JetHTTP Batch | 381,134 ops/s | 142,298 | 4.78 | 216 | 1.064
fasthttp | 333,801 ops/s | 143,315 | 5.52 | 235 | 1.144
Fiber 3.7.0 | 325,546 ops/s | 142,328 | 5.75 | 235 | 1.132
Shanraq ReadHTTP | 186,145 ops/s | 93,964 | 10.25 | 2,206 | 1.364
Gin | 178,092 ops/s | 91,296 | 10.78 | 2,633 | 2.822
net/http | 176,084 ops/s | 89,812 | 10.87 | 2,646 | 2.999
Echo | 173,299 ops/s | 90,302 | 10.96 | 2,633 | 2.878
Chi | 165,696 ops/s | 87,793 | 11.51 | 3,270 | 3.104
Gorilla Mux | 156,237 ops/s | 81,979 | 12.26 | 3,725 | 3.216
Goravel (Gin) | 119,766 ops/s | 66,111 | 16.20 | 5,837 | 3.410
Laravel Go | 94,308 ops/s | 77,324 | 20.66 | 8,356 | 4.039

## PostgreSQL 16.14 · pool of 64

Server | 128 connections | 8 conn. ops/s | CPU µs/op | B/op | GET p99 ms
--- | ---: | ---: | ---: | ---: | ---:
Shanraq JetHTTP Batch | 60,551 ops/s | 27,817 | 21.29 | 1,778 | 4.052
Shanraq JetHTTP | 60,108 ops/s | 27,781 | 21.79 | 1,777 | 4.982
fasthttp | 57,992 ops/s | 27,430 | 21.82 | 1,770 | 4.901
Fiber 3.7.0 | 57,922 ops/s | 27,667 | 22.95 | 1,771 | 5.060
Gin | 51,954 ops/s | 26,387 | 27.12 | 4,540 | 4.764
Shanraq ReadHTTP | 51,324 ops/s | 27,056 | 26.16 | 4,131 | 4.800
Echo | 50,567 ops/s | 26,230 | 27.38 | 4,539 | 4.961
net/http | 50,254 ops/s | 26,310 | 26.64 | 4,550 | 5.165
Gorilla Mux | 49,145 ops/s | 25,990 | 28.11 | 5,630 | 4.760
Chi | 48,768 ops/s | 26,104 | 27.93 | 5,177 | 5.549
Goravel (Gin) | 44,480 ops/s | 24,917 | 33.77 | 7,753 | 5.615
Laravel Go | 39,311 ops/s | 23,717 | 40.81 | 10,270 | 6.389

## How to read the results

One operation is one HTTP request. Each round runs equal counts of POST,
GET, PUT, PATCH and DELETE in separate phases. Divide the total operations
by the sum of those five measured durations (harmonic mean of rates).
Rank by the median of four round scores at 128 connections. The client
checks status and response content. Warm-up, post-delete verification and
the separate eight-deep GET8 pipeline are excluded from the scores.
The two workloads contain 39,321,600 scored requests in total.

The order of adapters and concurrency levels rotates. Only one adapter
runs at a time. Client and server use separate CPU sets (4 and 2 vCPUs)
on Linux loopback. Read and write phases have separate warm socket pools,
with one pool active. ReadHTTP serves GET natively and hands write sockets
to net/http during warm-up. JetHTTP (`jet-single`) and JetHTTP Batch
(`jethttp`) use the same binary with BatchReads off and on respectively.
Ordinary phases send one request at a time per active socket.
The small difference between these two rows cannot establish a batching
benefit. Use GET8 for the pipeline experiment.

All adapters run the same JSON operations with request IDs and a four-second
budget. TLS, authentication, application monitoring and proxies are outside
the workload. The in-memory run uses polling and 65,536 timed requests per
phase. The database run uses timed contexts and 16,384 timed requests per
phase. Both warm up with 2,048 requests. PostgreSQL has two separate vCPUs
on an internal Docker bridge. Each request uses one autocommitted statement
through a prewarmed pool of 64 pgx connections. All 48 SQL checks matched
the expected counts and found zero remaining rows.

## Reproduce and verify

Use the repository revision containing this snapshot, Go 1.27.5 and Docker
with eight virtual CPUs. Run one workload at a time from the repository root.
See the [JetHTTP guide](../../jethttp.md#verify-locally) for setup and limits.

```sh
make perf-jethttp-inmemory
make perf-jethttp-crud64
```

Verify the archived runs and regenerate the website tables independently
of fresh measurements.

```sh
(cd docs/benchmarks/jethttp-20261222 && shasum -a 256 -c SHA256SUMS)
python3 -B scripts/perf/crud/snapshot.py | diff - cmd/site/templates/jet-tables.html
```

[In-memory rounds](memory.csv) · [Database rounds](postgres.csv) ·
[SQL checks](sql.csv) · [Database configuration](postgres.txt) ·
[Dependency versions](modules.txt) · [Runner](../../../scripts/perf/crud/run.sh)
