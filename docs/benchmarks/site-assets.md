# Website rendering and asset revalidation

Local measurements on 16 December 2026, macOS arm64, Apple M2 with eight
logical CPUs, Go 1.27.5. The baseline is `7a1f165`. The candidate renders
escaped Go snippets directly, skips parsing empty query strings and gives
embedded static files content validators. Neither build served public traffic.

## Page handlers

A cold operation builds the handler and renders the page once in an existing
Go process. A warm operation reuses a primed handler. Both include a new
response recorder and a full response body. Each cell shows minimum / median /
maximum in microseconds over five 250 ms runs. Allocations are medians.

| Page | Phase | Baseline µs | Candidate µs | Allocations before → after |
| --- | --- | ---: | ---: | ---: |
| / | Cold | 2572 / 2631 / 2714 | 2376 / 2420 / 2856 | 7748 → 6268 |
| / | Warm | 6.07 / 6.20 / 6.35 | 5.92 / 6.09 / 6.27 | 15 → 14 |
| /docs | Cold | 3686 / 3702 / 3735 | 2531 / 2542 / 2792 | 15449 → 6705 |
| /docs | Warm | 11.13 / 11.77 / 12.77 | 12.32 / 12.46 / 14.41 | 15 → 14 |
| /benchmarks | Cold | 2332 / 2348 / 2353 | 2314 / 2323 / 2331 | 6059 → 5901 |
| /benchmarks | Warm | 6.83 / 7.02 / 7.21 | 6.73 / 6.90 / 7.45 | 15 → 14 |

The documentation page has 15 highlighted Go snippets. Its median cold
time fell by 31.3% and median allocation count fell by 56.6%. Highlighting
only runs on the first render. Skipping empty query parsing saves one
allocation and 48 bytes on each warm path.

The short samples showed a slower warm median on `/docs`. A separate check
with six one-second samples per build reversed the direction. The baseline
measured 13.02 / 13.81 / 14.83 µs and the candidate measured
12.39 / 12.93 / 14.34 µs. Treat warm latency as inconclusive. The allocation
reduction held in both series.

## Concurrent HTTP

Each run sent 9,600 requests split evenly across the three pages with 16
clients and a server sharing the same process. The HTTP/1.1 loopback test
includes middleware, reading and hashing bodies, with no TLS or compression.
Every response matched its own build's reference. Values show the minimum /
median / maximum of the five runs, including the per-run p99.

| Metric | Baseline | Candidate |
| --- | ---: | ---: |
| Requests/s | 11042 / 11946 / 12084 | 11207 / 11684 / 12266 |
| p50 ms | 1.183 / 1.204 / 1.254 | 1.167 / 1.205 / 1.273 |
| p99 ms | 3.324 / 3.407 / 4.039 | 3.281 / 3.405 / 3.825 |
| Slowest request ms | 5.105 / 5.607 / 24.916 | 4.888 / 5.466 / 33.482 |

Median throughput was 2.2% lower and p99 was nearly unchanged. The ranges
overlap. These runs do not establish a throughput improvement.

## Repeat visits

The site test fetched the main stylesheet, theme script, current benchmark
JSON, book cover and brand SVG. Together they returned 982,927 uncompressed
body bytes. Sending each ETag back with `If-None-Match` produced five 304
responses with zero body bytes. Headers and round trips still cost time.
The five files span multiple pages. This is separate from the HTML load test.

## Reproduce

Build one test binary per checkout using `go test -c -o /tmp/base ./cmd/site`
and `go test -c -o /tmp/next ./cmd/site` respectively. Run from the candidate
checkout with the default site configuration.

```sh
go test ./cmd/site -run '^TestSiteAssetRevalidation$' -count=1 -v
cd cmd/site
for run in base next next base base next next base base next; do
  /tmp/"$run" -test.run '^$' -test.bench '^BenchmarkSite$' -test.benchtime=250ms
  /tmp/"$run" -test.run '^TestSiteLoad$' -test.v -site-load
done
for run in base next next base base next next base base next next base; do
  /tmp/"$run" -test.run '^$' -test.bench '^BenchmarkSite$/^docs$/^Warm$' -test.benchtime=1s
done
```

## HTTP hot path and memory efficiency

In a separate session on the same machine, both builds included the site
changes above and the same new benchmark harness. The baseline used
`view/static.go` and `observe/response.go` from `7a1f165`. The candidate
grouped response header values in two request-owned arrays and reused a
cleared buffer for monitored streams when the writer lacked `io.ReaderFrom`.
Compare builds within this session. Machine speed differed between sessions.

### Warm handlers

`BenchmarkSiteHandler` includes routing, host and browser policy checks,
request IDs and monitoring. The writer counts bytes without storing the
response or providing a native read path. CSS is 24,556 bytes and JSON is
a 100,550-byte static file. These are file transfers, not JSON encoding.
Time is minimum / median / maximum in ns. Bytes and allocations per request
are medians from five 250 ms samples.

| Request | Before ns | After ns | Bytes before → after | Allocations before → after |
| --- | ---: | ---: | ---: | ---: |
| Docs 200 | 1094 / 1121 / 1129 | 951 / 959 / 965 | 608 → 608 | 10 → 7 |
| Docs 304 | 1256 / 1286 / 1335 | 1165 / 1185 / 1187 | 624 → 624 | 9 → 7 |
| CSS 200 | 5207 / 5731 / 5790 | 2572 / 2630 / 3380 | 25296 → 724 | 17 → 16 |
| CSS 304 | 1524 / 1546 / 1552 | 1532 / 1546 / 1574 | 616 → 616 | 10 → 10 |
| JSON 200 | 7342 / 7762 / 8126 | 3901 / 3919 / 3967 | 33502 → 732 | 17 → 16 |
| JSON 304 | 1607 / 1634 / 1646 | 1601 / 1628 / 1655 | 624 → 624 | 10 → 10 |

The separate response recorder benchmark measured cold `/docs` at
1494 / 1524 / 1530 µs before and 1515 / 1518 / 1535 µs after.
Warm `/docs` measured 8.73 / 9.32 / 10.08 µs before and
9.00 / 9.22 / 10.56 µs after, with 14 → 11 allocations. Both warm
recorders allocated 66,640 bytes per request including the body copy.

### Local TLS and concurrency

`BenchmarkSiteTransfer` fetched the JSON file sequentially over a warmed TLS
connection. Each iteration checked the negotiated protocol, status and SHA-256.
Both client and server allocations count. Times are in µs.

| Protocol | Before µs | After µs | Bytes before → after | Allocations before → after |
| --- | ---: | ---: | ---: | ---: |
| HTTP/1.1 | 144.35 / 144.64 / 145.41 | 144.15 / 145.54 / 154.27 | 48258 → 48747 | 120 → 120 |
| HTTP/2 | 189.80 / 190.68 / 193.92 | 184.26 / 184.62 / 197.59 | 89033 → 55853 | 155 → 151 |

HTTP/2 allocated 37.3% fewer bytes per transfer. HTTP/1.1 already provided
a native transfer path. The measurements describe allocation traffic, not
resident memory. A fallback copy can hold a 32 KiB buffer while it runs.

The mixed HTML test used the same 16 clients and 9,600 requests per run as
above. All 480,000 measured responses passed verification. Each row shows
minimum / median / maximum across runs. The p99 figures summarize per-run
percentiles. Throughput moved in opposite directions in the two series,
so there is no clear throughput gain.

| Runs per build | Before req/s | After req/s | Before p99 ms | After p99 ms |
| --- | ---: | ---: | ---: | ---: |
| 5 | 16545 / 16770 / 16903 | 16165 / 16434 / 17207 | 2.440 / 2.462 / 2.520 | 2.450 / 2.522 / 2.569 |
| 20 | 14722 / 16837 / 17936 | 16254 / 17024.5 / 17890 | 2.362 / 2.499 / 3.535 | 2.334 / 2.454 / 2.560 |

### Repeat the hot path comparison

From the repository root, use the Go build overlay to change only the two
implementation files in the baseline binary. Both binaries run identical tests.

```sh
set -eu
work=$(mktemp -d)
git show 7a1f165:view/static.go > "$work/static.go"
git show 7a1f165:observe/response.go > "$work/response.go"
printf '{"Replace":{"view/static.go":"%s/static.go","observe/response.go":"%s/response.go"}}' \
  "$work" "$work" > "$work/old.json"
go test -overlay="$work/old.json" -c -o "$work/before" ./cmd/site
go test -c -o "$work/after" ./cmd/site
cd cmd/site
for run in before after after before before after after before before after; do
  "$work/$run" -test.run '^$' -test.bench '^BenchmarkSite(Handler|Transfer)?$' -test.benchtime=250ms
  "$work/$run" -test.run '^TestSiteLoad$' -test.v -site-load
done
for i in 1 2 3 4 5; do
  for run in before after after before; do
    "$work/$run" -test.run '^TestSiteLoad$' -test.v -site-load -test.count=2
  done
done
```
