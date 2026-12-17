# Production HTTP transport and allocation costs

17 December 2026 · Apple M2 · Darwin arm64 · Go 1.27.5 · GOMAXPROCS=2

## What changed

With the default server, the monitor now encodes 32 correlation IDs at
once. Each ID gets 26 independent random characters. The pool lends one
batch to one caller at a time. Refilling creates a new immutable string.
A long-lived ID can retain up to 832 bytes of string data. Metadata,
request contexts and writable header slices remain request-specific.

On the loopback read backend, the outer monitor can install its context
directly on a fresh request before application code runs. The transport
passes the original cancellation scope to the monitor. Only the exact
monitor type qualifies. An intervening wrapper or a normal `ServeHTTP`
call keeps the original request and receives the usual copy semantics.
No request is recycled.

## Production comparison

Run `PERF_BASE=bfc0024 make perf-production-pair` from the repository
root. The offline driver uses the same client, host allowlist, request IDs,
metrics and response policy for both revisions. It checks status, media
type, response body, a second lookup ID, the request ID length, nosniff
and the presence of the content security policy. Run `make perf-production`
to exercise requests with cookies and check for repeated IDs as well.

The [local paired report](production-transport-m2.json) compares bfc0024
with the working tree, including the previously uncommitted JSON changes.
Each row uses eight warm batches of 10,000 requests, with 500 warmup
requests and eight clients. The server runs in its own process. Memory
counts include control traffic. The file also contains one-client data
and 64 untraced fresh starts per route and build. Arrows show the
reference and candidate medians in that order.

| Server | Route | Allocations/req | B/req | Requests/s | Change | p99 µs |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| shanraq net/http | `/items/42` | 22.01 → 21.05 | 2,883 → 2,879 | 69,274 → 69,361 | +0.12% | 400.6 → 386.4 |
| shanraq net/http | `/items` | 21.01 → 20.05 | 2,867 → 2,863 | 68,695 → 68,485 | −0.31% | 395.3 → 396.9 |
| shanraq readhttp | `/items/42` | 8.04 → 6.07 | 1,465 → 1,141 | 80,897 → 81,575 | +0.84% | 365.2 → 348.4 |
| shanraq readhttp | `/items` | 7.04 → 5.07 | 1,441 → 1,117 | 81,875 → 80,692 | −1.45% | 358.1 → 363.0 |

The allocation reduction is consistent across both workloads. Throughput
and p99 moved in opposite directions on the lookup and list. The list
won only two of eight rounds on each transport. No general speedup is
established. The default server still parses MIME headers and clones
response headers when committing the application response.

## Separate comparison with Fiber

The [three local diagnostic runs](transport-fiber-m2.json) use the
plain handlers from `make perf-cold`. Each row has 21 untraced first
requests and 21 warm batches at eight clients. The throughput target
was a median within 3% of Fiber on both routes. The last column is
the median of the per-batch p99 values. All measurements use local
HTTP/1.1 connections without TLS or a proxy.

| Server | Route | First µs | Requests/s min / median / max | Compared with Fiber | p99 µs |
| --- | --- | ---: | ---: | ---: | ---: |
| shanraq net/http | `/items/42` | 318.5 | 76,984 / 78,821 / 80,315 | −12.10% | 370.9 |
| shanraq readhttp | `/items/42` | 320.7 | 76,194 / 89,369 / 91,982 | −0.33% | 337.5 |
| Fiber 3.7.0 | `/items/42` | 350.8 | 85,863 / 89,668 / 91,572 | Reference | 316.4 |
| shanraq net/http | `/items` | 319.0 | 49,889 / 76,816 / 77,985 | −12.40% | 380.5 |
| shanraq readhttp | `/items` | 321.2 | 82,678 / 88,668 / 92,042 | +1.11% | 330.6 |
| Fiber 3.7.0 | `/items` | 362.8 | 69,012 / 87,693 / 89,598 | Reference | 316.2 |

Only the experimental read backend met the throughput target. Across
the three series its median differed from Fiber by less than 1% on the
lookup and less than 2.3% on the list. Its combined median p99 was 6.68%
higher on the lookup and 4.57% higher on the list. This backend accepts
bounded GET and HEAD requests behind a trusted local proxy. Keep the
default server for general HTTP workloads.

These plain handlers omit the monitor, so the comparison describes the
transport gap and cannot measure the effect of the monitor changes.
The [preceding sample](cold-start.md) already showed similar read
throughput. All three series above were run after the final changes
and audit. Use a clean checkout and `make perf-fiber` for a release
comparison.
