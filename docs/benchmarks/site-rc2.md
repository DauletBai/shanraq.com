# Public HTML performance in RC2

16 December 2026 · Apple M2 · macOS arm64 · Go 1.27.5 · eight logical CPUs.
The baseline is `eff5458` with the benchmark harness copied in. The comparison
uses the RC2 working tree with the metadata and static handler changes,
before the final release copy and kit checksums. These are local website
measurements. The JSON server comparison is a separate workload.

## Cold and warm handlers

Five 250 ms samples per case, including a fresh response recorder for every
request. Cold builds a new site handler and serves one request inside the
existing Go process. Warm primes it once and reuses it. Neither measures
process launch, sockets or TLS. Times show minimum / median / maximum in
microseconds. Allocations show the median count per operation.

| Page | Phase | Before (µs) | RC2 (µs) | Allocations before → RC2 |
| --- | --- | ---: | ---: | ---: |
| / | Cold | 2404 / 2428 / 2456 | 2554 / 2566 / 2617 | 7574 → 7744 |
| / | Warm | 247.79 / 249.35 / 253.08 | 6.03 / 6.13 / 7.15 | 1981 → 15 |
| /docs | Cold | 3496 / 3519 / 3520 | 3666 / 3684 / 3726 | 15285 → 15446 |
| /docs | Warm | 1282.15 / 1284.32 / 1289.01 | 11.82 / 12.70 / 12.97 | 9695 → 15 |
| /benchmarks | Cold | 2203 / 2207 / 2231 | 2346 / 2349 / 2362 | 5894 → 6057 |
| /benchmarks | Warm | 33.03 / 33.04 / 33.98 | 6.16 / 6.21 / 6.42 | 302 → 15 |

The cold median increased by 0.14–0.17 ms. Each static handler retains one
rendered representation and its SHA-256 validator. Storage scales with
the number and size of registered pages, independent of query strings.
Template failures persist until handler replacement. Test every static route
before serving traffic. Keep forms, sessions and personalized responses dynamic.

## Concurrent HTTP

One process ran both the HTTP/1.1 loopback server with framework middleware
and 16 closed-loop clients. Each client made 600 requests, cycling through
the three paths equally after a reference GET per path. No compression, TLS
or proxy. Each completed body had to match the reference hash for its build.
The table preserves execution order. Latency includes body verification.

| Build | req/s | p50 ms | p99 ms | Max ms |
| --- | ---: | ---: | ---: | ---: |
| Before | 2618 | 4.970 | 20.176 | 33.286 |
| RC2 | 11297 | 1.278 | 3.499 | 5.062 |
| RC2 | 8491 | 1.677 | 4.907 | 7.507 |
| Before | 2188 | 5.978 | 23.527 | 37.907 |
| Before | 2263 | 5.777 | 22.014 | 38.898 |
| RC2 | 8647 | 1.638 | 4.619 | 7.133 |
| RC2 | 7887 | 1.783 | 5.049 | 41.405 |
| Before | 2284 | 5.754 | 22.108 | 34.847 |
| Before | 2219 | 5.781 | 22.315 | 114.828 |
| RC2 | 8534 | 1.699 | 4.691 | 6.923 |

All 96,000 measured requests passed. Median throughput rose from 2,263
to 8,534 req/s. Median run p99 fell from 22.108 to 4.691 ms.
The fastest RC2 run exceeded the slowest by 43%. Short local runs share
CPU with the client. They cannot establish a sustained production ceiling.

```sh
go test ./cmd/site -run '^$' -bench '^BenchmarkSite$' -benchtime=250ms -count=5
go test ./cmd/site -run '^TestSiteLoad$' -count=5 -v -site-load
```
