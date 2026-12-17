# Extreme tail latency and server CPU

17 December 2026 · Apple M2 · macOS arm64 · Go 1.27.5

## Reproduce

Run `make perf-extreme` for a cold connection, one five-second warmup
and five measured five-second windows. The report is written to
`bin/perf/extreme.json`. Increase the duration with
`make perf-extreme PERF_ARGS="-windows 60"`. Run `make perf-tail-stability`
for the original shorter test without handler timing.

Both builds in this comparison use the same extended load generator.
The baseline uses the string encoder from bfc0024. To compare encoders
without checking out a different generator, run these commands from the
repository root with a temporary Go source overlay.

```sh
work=$(mktemp -d)
git show bfc0024:internal/respond/records.go > "$work/records.go"
printf '{"Replace":{"internal/respond/records.go":"%s/records.go"}}\n' "$work" > "$work/base.json"
go build -overlay "$work/base.json" -o "$work/before" ./cmd/perf/soak
go build -o "$work/after" ./cmd/perf/soak
for run in before1 after1 after2 before2 before3 after3; do
  GOMAXPROCS=4 "$work/${run%?}" -buffered-json -handler-stats \
    -rate 4000 -workers 32 -server-procs 4 -windows 5 -out "$work/$run.json"
done
```

## What is measured

The [64 KiB JSON workload](tail-stability.md) checks the complete body
and response headers on each transfer. Each process pair runs on the
same Mac with HTTP/1.1 loopback connections. The generator retains the
original schedule. A request dispatched 10 ms late or more is skipped
and reported separately. The 2 ms budget includes every late response
and every missed start, even when no RTT could be recorded.

- Scheduled latency includes time waiting for a worker or the generator.
- RTT starts at dispatch and ends after reading and verifying the body.
- Handler timing starts at entry to the monitored application and ends
  when it returns. This includes blocking writes inside the handler.
  Parsing before entry and any final socket flush after return are outside
  this interval. Overlap means another handler was active at entry.
- Handler histograms and CPU use independent server-side sampling.
  A completion near a boundary can land in an adjacent window. Counts
  cannot be paired with individual client requests or used to subtract
  one percentile from another. The optional timing wrapper runs only
  in the benchmark child process.
- p99.99 uses the exact nearest rank for each group with at least
  10,000 observations. With 20,000 responses it represents the third
  slowest response. With even one miss it represents the second slowest.
  A single pause can move the result considerably.

## Results

Each row shows minimum / median / maximum across 15 warm windows per
build. Cold rows use the first connection in each of three runs.

| Metric | Before | After |
| --- | ---: | ---: |
| Cold TCP connect, µs | 206 / 323 / 469 | 274 / 371 / 736 |
| First response after connect, µs | 322 / 378 / 786 | 336 / 455 / 791 |
| RTT p99, µs | 187.38 / 213.12 / 338.62 | 143.83 / 149.29 / 222.58 |
| RTT p99.9, ms | 0.271 / 0.337 / 22.871 | 0.206 / 0.220 / 11.841 |
| RTT p99.99, ms | 0.365 / 0.532 / 30.029 | 0.248 / 0.309 / 20.300 |
| Maximum RTT, ms | 0.398 / 1.297 / 33.580 | 0.304 / 0.427 / 20.334 |
| Scheduled p99.99, ms | 0.397 / 0.943 / 38.507 | 0.282 / 0.356 / 21.782 |
| Server CPU seconds per window | 3.136 / 3.144 / 3.179 | 2.181 / 2.204 / 2.225 |

Totals across 300,000 scheduled arrivals per build, excluding warmup.

| Metric | Before | After |
| --- | ---: | ---: |
| Verified responses | 299,845 | 299,902 |
| Missed starts | 155 | 98 |
| RTT ≥2 ms | 388 | 111 |
| Handler completions >2 ms | 21 | 5 |
| Scheduled latency ≥2 ms or missed | 755 | 385 |
| Server CPU seconds | 47.24 | 33.07 |

[All windows and cold samples](extreme-tail-m2.csv) include warmup as
window zero. The server consumed about 30% less CPU over the same
75 seconds of measured load. Per-run CPU seconds per scheduled second
fell in all three pairs (0.632 to 0.443, 0.628 to 0.438, 0.629 to 0.441).

The extreme tail was less predictable. The second run had a **higher**
median window p99.99 RTT after the change (14.045 ms versus 0.416 ms).
All 98 misses on the new build came from that run. Its other two runs
had no misses. Five handler completions exceeded 2 ms on the new build,
while 111 client round trips took at least 2 ms. There were no recorded
server GC completions during those 111 round trips. Those counts do not
identify the cause of individual stalls.

The first response after connecting also had a higher median (455 versus
378 µs) across only three cold starts. Recheck cold and warm behavior
on a separate client and server before setting a production budget.
These measurements cover one HTTP/1.1 payload on loopback.

## String encoding

For strings of 64 bytes or more that fit the available buffer, the
encoder checks eight bytes at a time for controls and non-ASCII data.
It searches the safe prefix for a quote or backslash. The standard Go
encoder quotes the remaining suffix, including any UTF-8 validation.
On invalid input it retries the complete string for consistent error
reporting. The fast path uses no unsafe conversions or cached responses.

Median ns/op across four alternating 180 ms samples with a preallocated
destination and four Go processors. All cases measured zero allocations
inside the quoting helper.

| Input | Before | After |
| --- | ---: | ---: |
| Short ASCII | 14.51 | 14.53 |
| 65,528 ASCII bytes | 64,404 | 17,108 |
| Repeated Unicode text | 30,091 | 30,077 |
| Repeated newlines | 42,006 | 41,974 |
| Quote at the end of 16 KiB | 16,264 | 4,421 |

Run `go test -run '^$' -bench '^BenchmarkQuoteField$' -cpu=4 -benchmem -benchtime=180ms -count=4 ./internal/respond`
with and without the baseline overlay above. To check the result against
Go's encoder, run `go test -run '^$' -fuzz '^FuzzLongQuote$' -fuzztime=15s ./internal/respond`.
