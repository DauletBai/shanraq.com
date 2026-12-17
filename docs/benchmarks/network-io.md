# HTTP/1.1 response framing and socket writes

17 December 2026 · Go 1.27.5 · Apple M2 · darwin/arm64 · four Go processors

The default Shanraq application now sets `Content-Length` for a complete
buffered JSON or HTML response of at least 8 KiB when the full monitor
receives an uncommitted HTTP 200, 201 or 202 on a Go HTTP/1.1 server.
In the local test this eliminated a final write containing the chunk terminator.
Smaller replies keep the server's original framing.

## When the optimization applies

The [monitor](../../observe/response.go) uses the byte length after
successful rendering. HEAD can advertise the same length as GET while
Go suppresses the response body. The policy excludes CONNECT, upgrades,
HTTP/2, streaming, partial responses, previously committed responses and
the experimental read transport. It leaves existing length, encoding,
transfer encoding, range and trailer headers alone. The server still
handles connection lifetime, cancellation and writes.

The fast path expects a complete representation. Middleware that changes
the body should wrap the response writer inside the monitor or declare
its encoding before calling the handler. To suppress automatic length
assignment, set `w.Header()["Content-Length"] = nil` before rendering.
Use a streaming handler when writing a response in multiple parts.

## Direct TCP traces, 17 December

Each cell counts server write entries for 64 verified responses on one
connection. The trace uses a synthetic GET to hold the request constant
across both transports and vary only the response. A separate
[POST test](../../observe/framing_test.go) checks 201 and 202 with a
request body, multibyte JSON and reuse of the same connection.

| Status and body | Before, stock Go | Current, stock Go | Current, local Go patch | Experimental read server, stock Go |
| --- | ---: | ---: | ---: | ---: |
| 200 · 128 B | 64 | 64 | 64 | 64 |
| 200 · 4 KiB | 128 | 128 | 128 | 64 |
| 200 · 8 or 16 KiB, each | 128 | 128 | 64 writev | 64 |
| 200 · 64 KiB | 128 | 128 | 64 writev | 64 writev |
| 201 · 16 KiB | 192 | 128 | 64 writev | 64 |
| 202 · 16 KiB | 192 | 128 | 64 writev | 64 |

Unmarked counts are ordinary writes. The new trace keeps the real TCP
socket visible to the server. Wrapping it in a counter would disable the
[vectored write experiment](../../contrib/go/http1-vector.patch).
The script counts each matching server transition to a syscall once,
including retries. A single writev can carry both header and body.
TCP packet counts and end-to-end speed require separate measurements.

Adding a ninth header has a cost. In the original framing check with the
default browser policy and 16 KiB JSON, the combined client and server
benchmark for 201 and 202
went from 49 to 53 allocations per exchange, about 1.1 KiB extra.
Allocation profiles showed larger header maps and snapshots on the server
and a smaller transfer reader on the client. All six browser policy
headers stayed in place. The 200 control stayed at 53 allocations.
The vector experiment kept the same per-exchange allocation count after
the first request. Timings varied across runs, so these counts alone
do not establish a throughput improvement.

### Reusing the length field

For large buffered responses the normal browser policy already supplies
`nosniff`. Shanraq uses the second response-owned value slot for
`Content-Length` and keeps the last decimal size on each pooled recorder.
Only the number and its formatted string survive reuse. A different byte
count requires formatting again. No header map, value slice or payload is
shared between requests.

In six alternating pairs of 2,048 warm exchanges with a fixed 16 KiB
payload, the combined allocation count fell from 53 to 51 for each of
200, 201 and 202. The allocation profiles attributed the difference to
the header value slice and decimal formatting. The larger Go header map
and its snapshot still account for most of the extra bytes. The handler
budget in `make perf-allocations` excludes the transport and client.

## HTTP 200 connection and syscall counts, 16 December

Each case made 64 sequential requests on a single fresh HTTP/1.1 loopback
connection. The [test](../../cmd/perf/network_test.go) counts server
`net.Conn` calls and bytes. A separate Go runtime trace identifies a
transition to a syscall with both the matching server frame and
`syscall.Write` or `syscall.Read` in its stack. One transition counts
once even when the trace repeats the stack. These are runtime events,
not a packet count. A connection write may require several system calls.

| Body | Connection writes | Write syscall entries | Read syscall entries | HTTP response bytes incl. headers |
| ---: | ---: | ---: | ---: | ---: |
| 128 B | 64 → 64 | 64 → 64 | 164 → 156 | 38,080 → 38,080 |
| 4 KiB | 128 → 128 | 128 → 128 | 173 → 166 | 293,312 → 293,312 |
| 8 KiB | 192 → 128 | 192 → 128 | 184 → 190 | 555,456 → 554,240 |
| 16 KiB | 192 → 128 | 192 → 128 | 194 → 194 | 1,079,744 → 1,078,592 |
| 64 KiB | 192 → 128 | 192 → 128 | 194 → 194 | 4,225,536 → 4,224,320 |

All runs recorded 129 calls to `net.Conn.Read`, of which 64 returned
data. The server also checks for disconnection. Read syscall counts
vary with scheduling and retries. The change targets writes only.
The one-third reduction applies to write entries for the three larger
sizes on this machine. Buffer sizes, TLS and the operating system can
change the result.

## Timing without tracing or counters

Six pairs used the local tree based on `7a1f165` immediately before and
after the framing change. Both builds used the same test harness. The
first build alternated between pairs. The client and server shared a
process. Each case timed one cold connection to a listening server,
then a warm batch in a separate client pool after one warmup per client.
Each client kept one request outstanding. The client checked the status,
media type and entire JSON body. Both builds used the default monitor and
browser policy. The measurements include encoding, client reads and
verification, without TLS, database work or successful access logs.

Each large batch used 4,096 requests. Throughput shows min / median / max.
Latency columns show the median cold time and median of the warm batch
p99 values, in microseconds. The arrows go from before to after.

| Body | Clients | Before, requests/s | After, requests/s | Median change | Cold µs | Warm p99 µs |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 16 KiB | 1 | 8,812 / 10,073.5 / 10,961 | 7,560 / 10,083 / 10,173 | +0.09% | 400.25 → 370 | 251.65 → 258.8 |
| 16 KiB | 32 | 21,343 / 22,354 / 22,769 | 17,571 / 22,469.5 / 23,088 | +0.52% | 233.05 → 251.6 | 4,498.5 → 4,604.5 |
| 64 KiB | 1 | 5,287 / 5,368 / 5,493 | 5,036 / 5,430.5 / 5,584 | +1.16% | 329.4 → 338.65 | 365.65 → 359 |
| 64 KiB | 32 | 9,176 / 9,503.5 / 10,348 | 9,027 / 9,657.5 / 10,301 | +1.62% | 321 → 316.55 | 11,599 → 12,397 |

The unchanged small lookup served as a control with 16,384 requests
per batch. Its median rates moved by +0.02%, −0.45% and +4.78% at 1,
32 and 128 clients. The overlapping ranges and control variation preclude
a general throughput claim. Compare only paired measurements on the
same machine.

## Longer check at 64 KiB and 32 clients

The primary series showed a 6.88% increase in median warm p99 at this
size. A second series used 16,384 requests per batch, six new pairs and
the opposite initial build order. Keep the two series separate because
their batch sizes and observed ranges differ.

| Measure | Before, min / median / max | After, min / median / max | Median change |
| --- | ---: | ---: | ---: |
| Warm requests/s | 4,152 / 7,779 / 11,058 | 5,094 / 7,569 / 10,845 | −2.70% |
| Warm p99 µs | 9,973 / 14,994.5 / 34,711 | 10,516 / 15,722.5 / 23,403 | +4.86% |
| Cold µs | 286.9 / 452.75 / 543.2 | 340.5 / 444.85 / 563.9 | −1.74% |

Four of the six longer pairs had lower p99 with the change, yet the
median of all six p99 measurements increased. The write count reduction
was reproducible. A latency improvement was not. Before deployment,
repeat with separate client and server hosts on the target Linux system
and measure request latency at a fixed arrival rate.

## Reproduction

```sh
make perf-network-io
make perf-network-trace
go test -run '^$' -bench '^BenchmarkUnifiedHTTP$' -cpu=4 -benchtime=16384x -count=6 ./cmd/perf
go test -run '^$' -bench '^BenchmarkNetworkIO$/^bytes=65536$/^clients=32$' -cpu=4 -benchtime=16384x -count=6 ./cmd/perf
```

The first command runs connection counters and direct TCP checks followed
by untraced timings. `BenchmarkNetworkTransfer` measures the first
exchange after dialing and then 2,048 sequential warm exchanges, including
response verification. `BenchmarkNetworkIO` includes dialing in its cold
measurement and uses a separate warm pool. The optional
[trace script](../../scripts/perf/network-trace.sh)
uses the Go 1.27 Unix trace format and saves traces in
`bin/perf/network-trace/`. Other platforms or Go versions can use
different syscall symbols. Keep raw traces local. The script stops if it
cannot find matching read and write stacks. To compare Go builds on the
current tree, run `TRACE=1 COUNT=1 BENCHTIME=50x bash contrib/go/check-servemux.sh vector`.
The script applies the patch in a temporary directory.

The commands measure the current checkout. To compare revisions, build
one binary per snapshot with `go test -c -o http.test ./cmd/perf`.
Alternate the binaries with the same workload flags, the `-test.` prefix
and one repetition per process. The [16 December results](network-io-m2.txt)
include both HTTP 200 builds in execution order.
