# Local net/http experiments

This directory contains independent experiments with the Go standard library.
Shanraq builds with stock Go. No build, install or release target applies these
patches.

## HTTP/1 vectored writes

The [vector experiment](http1-vector.patch) targets Go 1.27.5. When
the entire fixed-length body arrives in one write of at least 4 KiB
and header bytes remain buffered, a plain TCP server can send both
slices with `net.Buffers.WriteTo`. TLS, wrapped connections, HEAD,
chunked replies and already flushed headers keep their existing paths.
The OS may require several attempts to complete the write.

The draft adds one pointer per connection. Only eligible connections
allocate a pair of reusable descriptors. The code clears both slices
after each attempt, including failed flushes. The internal test checks
header and body byte counts, context cancellation, short writes,
repeated failures and reuse. A second test uses an expired TCP write
deadline. The [transport test](../../cmd/perf/network_test.go)
checks complete responses on real TCP connections.

```sh
COUNT=3 BENCHTIME=2048x RACE=1 bash contrib/go/check-servemux.sh vector
COUNT=1 BENCHTIME=50x TRACE=1 bash contrib/go/check-servemux.sh vector
```

The second command records separate stock and candidate traces under
`bin/perf/network-trace/`. The counting listener wraps the socket and
therefore cannot exercise this optimization. Use the unwrapped trace
for the [write comparison](../../docs/benchmarks/network-io.md).
This experiment has only been tested locally against the release toolchain.
It still needs review against Go master and measurements on Linux.

## HTTP/1 connection buffers

The [writer experiment](http1-writer.patch) targets Go 1.27.5. It borrows
the 4 KiB response writer after parsing the first request, before handling
`Expect`. A flushed writer goes back to the pool if fewer than four bytes
are ready for the next request. The reader stays attached, preserving
partial input. The server keeps its existing deadlines. The test covers
pipelining, idle reuse, 100 Continue, 417 and connection hijacking.

Run the writer experiment on its own or with the other patches.
The script uses temporary overlays and the same Shanraq code for both
builds. Only the standard server uses the patched HTTP/1 writer.

```sh
COUNT=3 bash contrib/go/check-servemux.sh connections
RACE=1 bash contrib/go/check-servemux.sh all
```

The [connection diagnostic](../../docs/performance.md#http1-connection-buffers)
separates connections awaiting a first request from idle keep-alive connections.
Releasing the writer promptly can cost extra pool operations on active sockets.

This patch is a local comparison only. It does not apply to the
[Go master server](https://github.com/golang/go/blob/master/src/net/http/server.go)
inspected on 17 December 2026. That implementation already waits up to
50 ms before returning **both** empty buffers on idle keep-alive connections.
It still acquires a writer before parsing the first request. A contribution
would need to isolate the initial allocation and test it against master.
The master source was inspected without building or benchmarking it.

## Request memory

The [HTTP/1 patch](request-memory.patch) keeps three flags on the
connection for POST, HEAD and CONNECT. Keeping the method as a substring
held the entire request line, including the query, until the next request
or close. The handler still sees the full original method. The parser
also delays allocating the Request until the request line, URL, MIME
headers and duplicate Host check have succeeded.

The [textproto patch](mime-values.patch) uses the spare slots in the
existing header value array when a field's values end at the current
write position. A full array or a field whose values live elsewhere
uses ordinary append. Each shared slice has capacity equal to its length.
Parsing rules, accounting limits and the order of values are unchanged.

Run the two input changes together or combine them with the response
and routing drafts. All changes are applied in a temporary directory.

```sh
COUNT=3 BENCHTIME=150ms bash contrib/go/check-servemux.sh requests
RACE=1 bash contrib/go/check-servemux.sh all
```

### Idle connections

To measure the installed toolchain alone, run the diagnostic in isolation.

```sh
SHANRAQ_IDLE_MEMORY=1 go test -v -run '^TestIdleRequestMemory$' -cpu=2 -count=3 ./cmd/perf
```

The diagnostic uses Shanraq's default HTTP server and a minimal 204
handler on loopback. It keeps 64 connections open, sends a 32-byte query
value, a 60 KiB value, then a 32-byte value on each connection. After
every batch it waits for idle connections and runs two garbage collections.
The reported delta is HeapAlloc after the long batch minus the average of
the short controls. This process-wide measure includes the client. Small
positive or negative residuals are normal.

Local Go 1.27.5, Apple M2, darwin/arm64, GOMAXPROCS=2. Median of three
runs per method with only the two input patches enabled.

| Method | Stock extra bytes across 64 sockets | Patched extra bytes |
| --- | ---: | ---: |
| GET | 4,190,736 | 464 |
| POST | 4,190,208 | 592 |
| HEAD | 4,190,208 | 488 |
| CUSTOM | 4,190,320 | 0 |

This test deliberately uses long URLs to isolate retention. The saving
depends on request line length and the number of idle connections.

### Parsing allocations

Median of three 150 ms runs per case on the same host. The parser tests
use a resettable buffered reader without network I/O.

| Input | Stock B/op | Patched B/op | Stock allocations/op | Patched allocations/op |
| --- | ---: | ---: | ---: | ---: |
| EOF before the first line | 320 | 0 | 1 | 0 |
| Malformed field | 1,024 | 704 | 10 | 9 |
| Duplicate Host | 1,000 | 648 | 10 | 8 |
| Host only | 920 | 920 | 7 | 7 |
| Six Accept lines | 1,336 | 1,112 | 16 | 13 |
| Alternating Accept and Cookie | 1,256 | 1,160 | 17 | 15 |

The five built-in ReadRequest workloads retained their allocation counts.
These findings cover memory only. Throughput comparisons require separate
controlled runs on AC power.

Local tests covered net/http, net/textproto, net/http/httputil, net/mail
and mime/multipart. A separate differential check compared parsed fields
and errors for 4,096 inputs under three buffering patterns. All matched.
Both input patches passed an applicability check against Go master.
The upstream tree has yet to be built and tested.

## HTTP/1 response header snapshots

A handler can keep a map or a slice returned by `Header()` and modify it
after `WriteHeader`. The HTTP/1 server must preserve the committed values
while it buffers the response. The [header patch](response-headers.patch)
reuses only the private copy. The handler's map and the result of the
public `Header.Clone` method stay independently owned.

The server takes a snapshot at the same two points as stock Go. Up to
eight keys use a pooled map with room for eight values. More values use
separate storage. More than eight keys use the original clone path.
After writing the headers, the server detaches the snapshot and clears
the map and all eight string references before returning it to the pool.
Trailers still come from the handler's map. If writing never reaches this
point, the snapshot is left to the garbage collector. HTTP/2 is unchanged.

From the repository root, run the header tests alone or combine the drafts.
The default command without arguments still tests only ServeMux.

```sh
bash contrib/go/check-servemux.sh headers
RACE=1 bash contrib/go/check-servemux.sh both
```

For separate client and server processes, choose a fresh report path.
The same checkout supplies both builds. The candidate alone uses the Go
overlay. The report includes every round and stays outside the site data.

```sh
report_dir=$(mktemp -d)
PAIR_REPORT="$report_dir/headers.json" bash contrib/go/check-servemux.sh headers
```

### Server allocations per warm request

Local Go 1.27.5, darwin/arm64, Apple M2, GOMAXPROCS=2. Only the header
patch was enabled. The mixed router ran eight rotating rounds per case,
each with 500 warmup requests and 10,000 timed requests. The table uses
the median of all eight rounds at eight workers. Each case also had
64 fresh-process first responses and a separate one-worker measurement.

| Route | Stock B/req | Patched B/req | Stock allocations/req | Patched allocations/req |
| --- | ---: | ---: | ---: | ---: |
| `/items/42` | 2,559 | 2,031 | 20.04 | 17.04 |
| `/items` | 2,543 | 2,015 | 19.05 | 16.04 |
| `/other/42` | 2,879 | 2,351 | 21.05 | 18.05 |

The loopback read server bypasses this code. Its allocation counts
stayed within 0.01 allocations per request of the controls. Pool misses
can still allocate. The table measures allocation volume per request.
Peak memory and resident set size were outside the test. Timing varied across routes, with
a slow outlier on the ordinary handler. Repeat on AC power and Linux
before drawing conclusions about throughput or tail latency.

The snapshot microbenchmark includes construction of the response and
header serialization to a buffered discard writer. With eight keys it
went from 768 B and four allocations to 240 B and one allocation.
The 0, 9 and 32 key controls retained their original allocation sizes.
Grouping the two header flags together kept the response in its original
allocator size class on arm64.

The Go 1.27.5 suite for net/http passed with the two changes combined.
Focused race tests covered response headers, trailers, hijacking and
routing. The header patch also passed `git apply --check` against the
Go master files for header.go and server.go. Building and testing the
full upstream tree remains a separate step.

## ServeMux wildcard captures

### Why this matters

In Go 1.27.5, `ServeMux.Handler` returns the handler and pattern. It
discards the wildcard values computed by `findHandler`. For example,
looking up `GET /items/42` against `GET /items/{id}` builds a one-element
slice even when the caller only wants the pattern. Shanraq uses Handler
to let the standard mux confirm precedence after filtering typed routes.

The [patch](servemux-captures.patch) separates lookup from capture.
Handler, method discovery and trailing-slash probes skip wildcard storage.
ServeHTTP counts wildcards during traversal and allocates the result
once at the winning leaf. It fills the slots in path order while returning
from recursion. Failed branches leave no partial captures. A named
remainder takes one slot, and an implicit trailing-slash wildcard takes
none. Literal matching and segment unescaping still run in both modes.

The public API, legacy Go 1.21 mux, HTTP parser and connection handling
remain unchanged. The patch adds a capture flag and a depth counter to
internal calls. Measure literal paths as a control.

### Reproduce

From the Shanraq checkout, with Git, Python 3, Bash and Go 1.27.5:

```sh
bash contrib/go/check-servemux.sh
```

The script applies the patch inside a temporary directory and runs Go
with an overlay. The stock overlay adds only the same test and benchmark.
Use `COUNT=1 BENCHTIME=50x` for a smoke test. For release measurements,
use AC power, disable low power mode, rotate build order between runs
and save the raw output for comparison. Run on Linux as well as macOS.
The patch is version-sensitive. Recheck it against a current Go checkout
before submitting it for review.

### Local findings

Go 1.27.5, darwin/arm64, Apple M2, GOMAXPROCS=2. These are allocation
measurements per operation. Timing on battery is excluded from release
comparisons. The first five rows measure only the mux. The last row
includes the Shanraq monitor, host checks and JSON response.

| Operation | Path shape | Stock bytes / allocations | Patched bytes / allocations |
| --- | --- | ---: | ---: |
| Handler | Literal | 0 / 0 | 0 / 0 |
| Handler | One wildcard | 16 / 1 | 0 / 0 |
| Handler | Three wildcards | 112 / 3 | 0 / 0 |
| ServeHTTP | Three wildcards | 112 / 3 | 48 / 1 |
| ServeHTTP | Two wildcards and named remainder | 376 / 9 | 72 / 2 |
| Shanraq GetJSON | One wildcard | 236 / 2 | 220 / 1 |

The TCP tests include both client and server. The warm results did not
show a consistent throughput gain. A separate stock-Go allocation profile
of 150,000 warm requests filtered to the server connection stack attributed
about 22% of allocated bytes to Header.Clone and 19% to readMIMEHeader.
Header snapshots preserve response semantics. This patch leaves them intact.

### Review notes

The full net/http suite passed on the local toolchain. Focused race tests
covered routing, redirects and path values. The patch includes regression
cases for backtracking, escaped segments, unnamed subtrees, HEAD fallback
and literal end markers. An additional local comparison of 6,930 request
combinations found identical patterns, status codes, Location and Allow
headers, response bodies and path values. The four modified source files
from Go master passed a patch applicability check only. A complete build
of master and review by Go maintainers are still pending.
