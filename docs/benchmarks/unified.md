# JSON lookups through the default HTTP server

16 December 2026 · Apple M2 · darwin/arm64 · Go 1.27.5 · four Go processors

For later changes to request IDs and policy storage, see the
[CPU and allocation profile](profile-http.md).

The [typed lookup](../architecture.md#typed-get-routes) uses the normal
Shanraq middleware and Go HTTP server. The isolated handler test saved
one heap allocation with monitoring enabled. The network runs show
overlapping throughput ranges at all three concurrency levels.

## Handler costs

Six measurements per case used an in-memory writer, a fresh request
copy and an allowed host. The timed path includes routing, monitoring,
request IDs, security policy and JSON encoding. Times are min / median /
max in nanoseconds. All samples in each row had the same allocation counts.

| Handler | ns/op | Bytes/op | Allocations/op |
| --- | ---: | ---: | ---: |
| JSON before | 795.5 / 824.65 / 842.0 | 560 | 6 |
| JSON after | 811.2 / 834.1 / 886.0 | 560 | 5 |
| GetJSON after | 809.8 / 815.7 / 822.4 | 560 | 5 |

The full monitor reserves two string slots alongside its request metadata
for the first buffered response. Each header has its own one-element slice.
The pooled writer releases its reference at the end of the request.
The byte cost for a JSON lookup stayed flat. A monitored handler that
never uses the slots reserves an extra 32 bytes on this architecture.
The bare router and metrics-only monitor do not reserve these slots.
A lower allocation count alone does not establish a speedup.

## TCP results

The client and server shared one process. Each sample timed the first
connection through body validation, then used a separate pool for warm
traffic. Each client sent one warmup request. The timed batch contained
16,384 sequential or concurrent GET requests to `/items/42`, with one
outstanding request per client. The client checked HTTP 200, JSON media
type and the expected body. Both builds used `shanraq.Handler` with
default configuration and `shanraq.NewServer`. The TCP test includes the
monitor and security headers. It omits the host allowlist, TLS, successful
access logs and database work.

| Clients | Build | Cold µs, median | Warm requests/s, min / median / max | Warm p99 µs, median |
| ---: | --- | ---: | ---: | ---: |
| 1 | Before | 281.05 | 21,358 / 22,450.5 / 22,530 | 83.475 |
| 1 | After | 276.9 | 22,043 / 22,524.5 / 23,759 | 82.79 |
| 32 | Before | 137.2 | 106,914 / 111,321.5 / 113,874 | 887.65 |
| 32 | After | 140.2 | 107,346 / 110,254 / 112,548 | 906.65 |
| 128 | Before | 153.25 | 106,016 / 114,774.5 / 115,201 | 2,673 |
| 128 | After | 144 | 109,840 / 113,973 / 114,285 | 2,697.5 |

The median warm rate changed by +0.33%, −0.96% and −0.70%, respectively.
At 32 and 128 clients the median p99 increased slightly. This local
experiment cannot establish a sustained throughput gain or a ranking
against other frameworks.

## Reproduction

Run `make perf-unified` for the current checkout and `make perf-allocations`
for the regression budgets. The [raw results](unified-m2.txt) preserve
six pairs of local builds based on `7a1f165` with prior working-tree changes.
The baseline was a snapshot taken immediately before this change.
Its benchmark used `shanraqRoutes(nil)` in place of `lookupMux()` for TCP.
The candidate used GetJSON. The TCP comparison includes both the adapter
and monitor changes. Both JSON handler rows use the original callback.
The build order alternated each pair, with a fresh benchmark process per
build and test. Six additional GetJSON handler samples ran together at
the end. Cold measures a new connection to a listening server, excluding
process startup. Each reported p99 is the median of six batch percentiles.
