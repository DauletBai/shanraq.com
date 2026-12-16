# HTTP/1.1 write batching for public lookups

Use this experiment for a trusted loopback proxy that sends several
independent GET or HEAD requests on the same connection before reading
their replies. Check the proxy's actual behavior first. Many concurrent
connections alone do not create a pipeline.

```go
mux := &readhttp.PublicMux{BatchWrites: true}
readhttp.GetJSON(mux, "/items/{id}", lookup)
backend := &readhttp.Server{Handler: mux}
```

The default is off. Keep it off for slow callbacks or when a client waits
for each reply. A slow lookup can hold up earlier replies in its group.
A batch runs sequentially on one connection and never waits for more input.
Only a directly mounted public mux qualifies. Middleware still handles
every request when the mux is wrapped. The first request uses the full
parser. The connection must already have a complete matching request
in its input buffer before it can defer a write.

The worker allocates an 8 KiB writer on the first eligible pair and
reuses it for the lifetime of the connection. At the default limit of
512 connections that adds at most 4 MiB of writer buffers. A group
ends after at most eight replies. Large responses, changed headers,
incomplete input and unmatched paths break the group. Earlier replies
are flushed before a blocking read or a return, even if the next handler
panics. Shutdown stops new dispatch and lets the current handler finish.
The transport test counts three application writes for 17 small responses
delivered in one read, including the initial reply. Kernel write counts
can differ.

## Reproduce

Run `make perf-pipeline` for Shanraq only. Run `make perf-pipeline-fiber`
for the same harness with Fiber v3.7.0 and fasthttp v1.78.0 in a temporary
module. The comparison writes module metadata to
`bin/perf/pipeline-modules.txt`. Run `make perf-allocations` separately
to check server allocations without a load generator.

[All six rounds](pipeline-m2.txt) used Go 1.27.5 on Apple M2, macOS arm64,
based on `7a1f165` with local changes. The client and server share four
Go processors and communicate over IPv4 loopback. Each case starts a
new server. Cold time covers the first dial and one validated response,
excluding process launch. Each socket completes one untimed lookup
before all clients start their timed work. Each round rotates the target
order and measures 65,536 warm responses per configuration.

At depth one the client sends one lookup for ID 42. At depth eight it
sends eight requests together for IDs 42 through 49. It parses every
response with `http.ReadResponse` and checks status, JSON media type,
exact body and ordering. The p99 clock runs from the start of a write
through verification of the **last** response in the group. A group
latency includes client work and is never divided by eight.

## Local results

Rates are minimum / median / maximum responses per second. Latencies are
medians in microseconds across the six runs. Percentages use unrounded
medians. Direct and batched use the same Shanraq build with the switch
off and on respectively.

| Clients | Depth | Server | Responses/s | Group p99 µs | Cold µs |
| ---: | ---: | --- | ---: | ---: | ---: |
| 1 | 1 | Direct | 52,814 / 53,895 / 57,338 | 32.7 | 132.1 |
| 1 | 1 | Batched | 49,883 / 53,214 / 55,148 | 37.8 | 119.2 |
| 1 | 1 | Fiber | 46,301 / 47,012 / 47,608 | 42.7 | 123.3 |
| 1 | 8 | Direct | 189,222 / 197,150 / 211,828 | 65.4 | 119.8 |
| 1 | 8 | Batched | 216,434 / 238,884 / 244,976 | 55.9 | 122.1 |
| 1 | 8 | Fiber | 195,798 / 196,910 / 197,732 | 65.4 | 126.9 |
| 32 | 1 | Direct | 191,001 / 223,240 / 233,096 | 447.2 | 126.2 |
| 32 | 1 | Batched | 214,413 / 230,844 / 233,463 | 420.0 | 121.3 |
| 32 | 1 | Fiber | 182,799 / 216,151 / 221,234 | 470.8 | 122.9 |
| 32 | 8 | Direct | 506,036 / 581,852 / 599,496 | 1,464.0 | 147.8 |
| 32 | 8 | Batched | 681,925 / 1,030,410 / 1,100,953 | 839.0 | 123.9 |
| 32 | 8 | Fiber | 651,716 / 864,986 / 913,713 | 903.9 | 112.6 |
| 128 | 1 | Direct | 210,596 / 237,340 / 240,052 | 1,344.5 | 152.0 |
| 128 | 1 | Batched | 222,935 / 232,714 / 243,150 | 1,394.0 | 128.1 |
| 128 | 1 | Fiber | 198,537 / 228,051 / 230,645 | 1,340.5 | 123.9 |
| 128 | 8 | Direct | 535,353 / 581,302 / 586,550 | 4,695.5 | 167.2 |
| 128 | 8 | Batched | 1,062,465 / 1,069,760 / 1,081,965 | 2,117.0 | 115.0 |
| 128 | 8 | Fiber | 812,882 / 934,376 / 940,598 | 2,213.0 | 118.9 |

At depth eight, batching increased median throughput by 21.2%, 77.1%
and 84.0% at 1, 32 and 128 clients respectively. At 128 clients it
reduced group p99 by 54.9% and exceeded the Fiber median rate by 14.5%.
At 32 clients the sample ranges for the two frameworks overlap.

At depth one, enabling the flag changed the median rate by −1.3%,
+3.4% and −1.9% respectively. No replies can be batched in this
case. At 128 clients the enabled run also had a higher p99 than both
direct Shanraq and Fiber. Keep these controls when measuring noise.

The server-only allocation check measured 1.065 allocations per lookup
over 800 pipelined requests and 1.059 over 1,024 sequential requests.
Both include connection setup in the replay and fit the 1.10 budget.

These numbers cover a small JSON record without TLS, authentication or
database work. The [earlier public route experiment](public-routes.md)
uses separate processes and a different client. Its throughput numbers
cannot be compared directly with this raw TCP harness. Verify the
workload on the target host before enabling the option.
