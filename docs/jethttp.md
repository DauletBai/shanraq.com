# JetHTTP · HTTP/1.1 for bounded JSON APIs

The preview package `shanraq.com/jethttp` serves a private backend with
its own HTTP parser, router and TCP server. It uses the Go standard
library without importing `net/http` or switching parsers. It has no
effect on existing Shanraq applications. The API may change. Run it on
loopback or an isolated test network until the proxy configuration,
authorization and failure handling have been reviewed for your application.

[Public API](../jethttp/jethttp.go) · [TCP tests](../jethttp/jethttp_test.go) ·
[Parser](../internal/jethttp/) · [Current CRUD baseline](benchmarks/jethttp-20261222/README.md)

## Try the preview

Use this checkout with Go 1.27.5. The RC4 module predates JetHTTP.
From the repository root, run `go run ./examples/jethttp` to start the
[book API](../examples/jethttp/main.go). To follow along outside the
repository, save the code below in a separate Go module and run
`go mod edit -replace=shanraq.com=/absolute/path/to/shanraq.com`,
`go mod tidy` and `go run .`. The example intentionally serves public
book metadata to local callers without authentication.

```go
package main

import (
	"context"
	"errors"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"shanraq.com/jethttp"
)

func getBook(ctx context.Context, in jethttp.Input) jethttp.Reply {
	if string(in.Param) != "42" {
		return jethttp.JSON(404, "missing book")
	}
	return jethttp.JSON(200, &struct {
		Title string `json:"title"`
	}{"A short history of Go"})
}

func main() {
	books := jethttp.Resource{Get: getBook}
	cfg := jethttp.Config{
		Host:           "example.test",
		AllowAnonymous: true,
		MaxInFlight:    64,
	}
	srv, err := jethttp.New(cfg, books.Routes("/books"))
	if err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:18082")
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		log.Fatal(err)
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(drain); err != nil {
			log.Print(err)
		}
		if err := <-done; !errors.Is(err, net.ErrClosed) {
			log.Print(err)
		}
	}
}
```

Try `curl --http1.1 -i -H 'Host: example.test' http://127.0.0.1:18082/books/42`.
Use Ctrl+C to drain. Calling `Close` forces cancellation. Wait for
`Shutdown` in the main goroutine even if `Serve` has already returned.
An accepted request can finish its reply. Idle sockets, incomplete bodies
and buffered follow-up requests are discarded. On deadline expiry the
server closes remaining connections and returns the context error. A
handler that ignores cancellation can continue running. Disconnects are
detected on I/O. Retrying a timed-out mutation requires application-level
idempotency because a timeout cannot roll back a write.

## Move an existing route

Start with one bounded JSON endpoint. Keep the domain service and database
pool. Replace the HTTP adapter and run it on a separate private listener.

| Existing Go handler | JetHTTP action |
| --- | --- |
| `r.Context()` | Use the action's `ctx` for database calls and cancellation |
| `r.PathValue("id")` | Read `in.Param` during the call and copy it if retained |
| `shanraq.Decode` | Call `in.Decode(&value)` and validate the business rules |
| `http.ResponseWriter` | Return `jethttp.JSON(status, value)` |
| `func(http.Handler) http.Handler` | Wrap a `jethttp.Action` with `jethttp.Middleware` |
| `shanraq.Run` | Build with `jethttp.New`, call `Serve` and wait for `Shutdown` |

A `jethttp.Resource` registers only the supplied actions. Check success,
malformed bodies, authorization failures, overload and cancellation against
the old service. Route a test prefix to the new listener at the proxy.
Keep browser sessions, HTML, SSE and WebSockets on the existing service.
To roll back, route the prefix back before draining the JetHTTP listener.
The RC4 `HTTP_NATIVE` flag only affects ReadHTTP.

## Access control and request data

Select exactly one policy. `AllowAnonymous: true` rejects requests carrying
Authorization. For protected services omit that flag and supply
`Authenticate func(context.Context, string) (string, bool)`. Its second
argument is the token without the Bearer scheme. Use a trusted verifier
that checks token validity and returns a nonempty subject on success.
Never log credentials or send them over an unprotected network. Provide
TLS on the client connection and protect the hop to the backend. See
[RFC 6750](https://www.rfc-editor.org/rfc/rfc6750.html#section-5.3).

Authentication runs before route lookup and application middleware on
requests with a valid host. Missing or rejected tokens yield 401 with a
Bearer challenge. Use `in.Subject` and the resource identifier to check
permissions for each action. For example, register a policy with
`jethttp.New(cfg, routes, requireAccess)` where the middleware is built
from a concurrency-safe permission check.

```go
func authorize(can func(subject, method, path string) bool) jethttp.Middleware {
    return func(next jethttp.Action) jethttp.Action {
        return func(ctx context.Context, in jethttp.Input) jethttp.Reply {
            if in.Subject == "" || !can(in.Subject, in.Method, string(in.Path)) {
                return jethttp.JSON(403, "forbidden")
            }
            return next(ctx, in)
        }
    }
}
```

Set `requireAccess := authorize(can)` before registration. Include HEAD in
read permissions. The server generates request IDs. Only selected headers
reach the action as `UserAgent`, `Accept` and `AcceptLanguage`. The token
is excluded. Treat header values as untrusted input.

Use `in.Query.Get("page")` or `in.Query["tag"]` for repeated values. Check
the number of values for single-valued parameters. Up to 32 pairs are
decoded with Go's URL form conventions. Bad escapes, empty keys, ASCII
controls, invalid UTF-8 and the key `access_token` are rejected. Never put
credentials in a URL.

## Routes, input and replies

|Resource field|Method|Example path|
|---|---|---|
|List|GET, HEAD|/books|
|Create|POST|/books|
|Get|GET, HEAD|/books/42|
|Replace|PUT|/books/42|
|Patch|PATCH|/books/42|
|Delete|DELETE|/books/42|

Only populated actions are registered. Individual `jethttp.Endpoint` entries
accept a literal path or a final named parameter. Literal routes win over
parameters. Duplicate registrations fail at startup. Middleware functions
wrap actions once at registration, outermost first. They can return early
or pass a derived context to the next action.

* Use `in.Decode(&book)` with a typed struct. Go JSON v2 rejects unknown
  struct fields, duplicate names and trailing values. Check required
  fields, lengths and business constraints separately. PATCH should
  distinguish omitted values from zero values.
* Body and ID are owned. Path and Param borrow the receive buffer.
  Copy them before retaining them. Use `jethttp.RequestID(ctx)` to correlate downstream
  work. The first request gets one ID. Requests 2–9 split 130 random
  bytes into eight disjoint 26-character base32 IDs. Starting at request
  10, each read of 260 bytes from `crypto/rand` supplies sixteen IDs.
  A single ID can retain a 416-byte immutable string. Short connections
  ending just after a refill can waste more bytes than with eight IDs.
  Use `strings.Clone(in.ID)` if retaining individual IDs for a long time.
  Use IDs for correlation only.
* Return `jethttp.JSON(status, value)` for 200, 201, 400, 401, 403, 404, 409,
  422, 429 or 503. Use `jethttp.Reply{Status: 204}` for an empty reply.
  If you decoded a plain request-local struct and it is safe to return
  every field, `jethttp.JSON(200, &book)` can avoid copies of the record.
  JSON still owns the encoded bytes. Select public fields explicitly if
  the input contains private data. Check custom marshalers before changing
  how an object is passed.
  Internal errors, invalid replies and panics yield a generic 500.
  Unavailable work yields 503.
  HEAD runs the read action without sending the body. Keep reads idempotent.

## Which context should I use?

`New` starts a normal Go timeout at dispatch. Use this default for
database calls, RPCs, middleware reading arbitrary values and handlers
waiting on `ctx.Done()`. `Polling: true` is an explicit alternative for
short synchronous operations. Both listeners use a fresh context per
request. Neither reuses IDs, timers or contexts between requests.

Starting with request 10, polling contexts on a connection share a
reference to the parent, the immutable ID block and a clock origin.
Each request records its own expiry relative to that origin. Idle time
between requests never consumes the next request's budget. An earlier
parent deadline or an offset that would overflow uses an absolute
deadline instead. Each request keeps its own cancellation state.
Keeping a context after dispatch does not retain other request contexts
or the mutable ID generator.
A retained ID alone does not keep the parent alive.

The deferred implementation fixes the deadline at entry,
bounded by the parent deadline. It checks the parent and the clock on
`Err()`. One atomic pointer records whether anyone needs a standard
context. Synchronous completion marks the scope canceled without allocating
a timer. If observation races completion, a single state wins and competing
observers cancel unused timers. A subscriber can therefore pay for an
extra allocation compared with VIII. The default timeout path is unchanged.
Reading the request ID or the deadline needs no timer. Waiting
on `Done()`, deriving a cancelable child or reading an unrelated value
materializes a standard context with the original deadline. Returning
cancels outstanding work. Late observers still see cancellation.
If both the parent and the deadline have expired before the first
observation, the parent can determine the cause. Use the eager default
if the exact order matters.

## Response buffer lifetime

The encoder reuses storage on the same connection. After a large response
leaves more than 16 KiB of capacity, eight consecutive writes of at most
4 KiB release the backing array. The next ordinary response starts at
512 bytes. If a large buffer is needed again, the threshold rises to
128 small writes for the rest of that connection. A pipeline counts as
one write. This favors retaining capacity for recurring bursts.

Idle time alone does not trigger a trim. The connection can still hold
the large buffer until another write or close. Sparse large responses
beyond the threshold can incur new allocations. These limits concern
encoder capacity only, independent of the maximum allowed JSON size.

## Pipelined reads

Set `Config.BatchReads = true` only for fast, independent GET and HEAD
handlers. When a client has already sent several complete requests on
one HTTP/1.1 connection, the server can send up to eight ordered replies
in one `net.Conn.Write`. It never waits for another request to fill a group.
An ordinary client that waits for each response gains no batching.

Each request still has its own ID, admission check, authentication,
context and action. The next request can join only after a 200 response,
while the accumulated replies fit in 4 KiB and less than half the write
budget has elapsed. The last reply can take the group over 4 KiB.
Incomplete frames, malformed headers and mutations stay in the normal
loop. Connection close, shutdown and the request limit end the group.

The first reply's write deadline applies to the whole group. A slow
later action can delay earlier replies or leave no time to write them.
Keep the default for unpredictable work or clients that need immediate
delivery. A single Go write can still require multiple kernel calls.

## Operational limits

|Setting|Default|Behavior|
|---|---:|---|
|MaxConnections|512|Close excess sockets before dispatch|
|MaxInFlight|MaxConnections|Return 503 and close when every action slot is busy|
|MaxRequests|0|Unlimited, or close after the configured number of replies|
|HeaderTimeout|5 s|First header or remaining bytes of an incomplete header|
|BodyTimeout|5 s|Finish reading an incomplete JSON body|
|IdleTimeout|15 s|Wait for the next request|
|WriteTimeout|5 s|Write one response or one group of responses|
|BatchReads|false|Combine buffered GET and HEAD responses|
|RequestTimeout|4 s|Cooperative timeout including the verifier and action|

Set a smaller in-flight limit to protect downstream pools. The limit covers
authentication through action completion. Incoming bodies and outgoing
writes are bounded separately by connection count, size and deadlines.
On busy sockets idle and write deadlines of one second or more can fire
up to 1% early, capped at 50 ms. Request deadlines remain independent.

## Proxy contract

The [loopback integration test](../jethttp/proxy_test.go) exercises a TLS
frontend with a fixed upstream Host and a small header allowlist. It sends
three requests to the same endpoint, with a test token only on the second
request. Only that request should reach the action. The test frontend
uses Go's standard reverse proxy. It is not part of the JetHTTP binary.
Run it with `go test -race -count=1 -run '^TestTLSProxy$' ./jethttp`.

* Send HTTP/1.1 to one configured Host with an optional explicit port.
  Host comparisons ignore ASCII case and include the port. Paths use
  simple ASCII segments. No escaped paths, dot segments or trailing
  slashes except the root. Headers including the request line fit in
  2,048 bytes. Header names are case insensitive, use a single space
  after the colon, and send each field at most once.
* Allowed fields are Host, User-Agent, Accept, Accept-Language,
  Accept-Encoding, Authorization, Content-Length, Content-Type and
  Connection (close or keep-alive). Configure the proxy to omit other
  fields including X-Forwarded-For. Do not rely on client IP information
  or on automatic compression or content negotiation.
* POST, PUT and PATCH require `Content-Type: application/json` and a
  decimal Content-Length of 1–65,536 without leading zeros. Repeated
  object members and invalid Unicode are rejected. GET, HEAD and
  DELETE have no body framing. Responses are limited to 65,536 bytes.
  Invalid framing closes the stream. See
  [HTTP/1.1 framing](https://www.rfc-editor.org/rfc/rfc9112.html#section-6.3).
* There is no built-in TLS termination, chunked transfer, upgrade,
  HTTP/2, streaming, retry policy or fallback. For general HTTP
  services see [production guidance](production.md).

## Verify locally

### Compare HTTP engines

Run these Docker workloads one at a time on an otherwise idle host:

* `make perf-jethttp-engines` alternates the public JetHTTP listener
  (batching off) and ReadHTTP over eight pairs without a database.
* `make perf-jethttp-inmemory` compares twelve configurations over four
  rounds with an in-memory store.
* `make perf-jethttp-crud64` repeats the twelve-way comparison with
  PostgreSQL and a fixed pool of 64 connections.

The CRUD runner updates a private offline journal after each run.
Use `make perf-history` to rebuild `benchmarks/history/index.html` and
its CSV tables. Keep this directory local. It includes raw diagnostics
and retains measurements after the temporary run directories are removed.
The ranking uses the median of four round scores. Each score is total
operations divided by total time for five equal-count sequential phases.
Inspect latency per method. GET8 is a separate pipelining workload.
Use paired runs to evaluate changes to the code. Rankings across
frameworks do not measure improvements over an older build.

### Database Updates with Fiber

`make perf-jethttp-updates` exercises the [Round 23-style local workload](../scripts/perf/tfb/README.md)
with 512 HTTP connections. One GET reads and updates 1, 5, 10, 15 or 20
random rows through pgx. The disposable PostgreSQL 17 database uses
asynchronous commit. Compare only matching row counts on the same host.
Keep these results separate from in-memory CRUD, synchronous PostgreSQL
CRUD and official TechEmpower results.

### PostgreSQL comparison

Run `make check-jethttp-postgres` for a short correctness check. Run
`make perf-jethttp-crud` for the full twelve-way comparison at 16 database
connections or `make perf-jethttp-crud64` at 64. The latter records the
pool limit in `postgres.txt` and checks the open session counts and pgx
acquisitions for every adapter. Keep rankings at different pool limits
separate. All commands need
Go 1.27.5, Bash, Python 3, OpenSSL, a local Linux Docker engine with
cgroup v2, eight virtual CPUs and a local `postgres:16` image. Fetch the
image with `docker pull postgres:16` if needed. The runner records its
image ID and server version. It uses a new internal network, random
credentials, a disposable PostgreSQL data volume and no host ports.
It removes the test containers, volume and network on exit.

* The server and client use two and four separate virtual CPUs. The
  database uses CPUs 6 and 7. HTTP runs over Linux loopback. SQL runs
  over the private Docker bridge. All containers share one physical
  machine, its memory subsystem and the Docker disk.
* Each adapter uses a fresh process, the same preconnected pgx pool size,
  a four-second context with an active timeout, and the same JSON action.
  Each request runs one parameterized statement with automatic commit.
  POST inserts, GET reads, PUT replaces both fields, PATCH updates stock
  and DELETE checks the affected row count. The database returns the
  persisted fields for POST, GET, PUT and PATCH. There is no ORM.
* Before each server starts, the runner creates a fresh logged table,
  checkpoints and resets statement statistics. It checks that `fsync`,
  `synchronous_commit` and `full_page_writes` are on. It includes neither
  setup nor the SQL audit in the timed phases.
* Each of four rounds alternates server order and connection levels.
  The second half rotates the adapter list and swaps CPU placement.
  Warm-up uses 2,048 requests per phase, followed by 16,384 measured
  requests per phase at each level. All twelve configurations use
  the same two socket pools and GET8 diagnostic described below.
  After the measured DELETE phase an untimed GET checks each missing ID. The smoke run uses 1,024 per phase.
* Inspect `rounds.csv`, `postgres.txt`, `sql.csv` and `summary.md` under
  the printed output directory. The runner checks SQL calls and row
  counts against `pg_stat_statements` and requires an empty table.
  A measured window has about 16 samples in the top 0.1%. Inspect
  round ranges before interpreting p99.9. The CPU, RSS and allocation
  columns cover the HTTP process only. Its write calls include SQL.
  This workload measures serial phases on small indexed records.
  It excludes TLS, WAN, proxies and multi-statement transactions.

For the local XI/XII control run `make perf-jethttp-db-pair`. It uses
eight alternating pairs, the same SQL protocol and `BatchReads` off.
Supply the local XI archive at `bin/perf/jet-XII/xi.tar.gz` or set
`JETHTTP_XI_ARCHIVE`. SHA-256 is
`5a076c150aebf031e63c631cb9f7e8aa53d98a6063b179a26d187250f8e6c328`.
The full twelve-way run needs no local archive.

### Pool size and commit latency

`make check-jethttp-pools` validates a short sweep without producing a ranking.
`make perf-jethttp-pools` runs JetHTTP with `BatchReads` off and 8, 16 or
32 preconnected pgx connections. It uses the PostgreSQL setup above.
All six pool orders run once. Each size occupies each position twice.
The HTTP connection order and CPU placement alternate. The 16-connection
reference is measured in the same rounds. The sweep leaves the pool size
of the cross-framework comparison unchanged.

`make check-jethttp-scaling` validates a short six-profile sweep.
`make perf-jethttp-scaling` compares fixed pools of 16, 24, 32, 48 and
64 with an elastic pgx pool. Across six rounds every profile runs once
in each position and directly follows every other profile once.
The elastic pool opens 16 sessions before warm-up, grows on demand up to
64, and checks every 250 ms for sessions idle for more than one second.
The two load levels share a process. Sessions can carry over between
levels. The CSV records the session counts at phase boundaries. This
experiment uses pgx's existing queue and leaves application defaults alone.

* The client samples pgx pool counters through the stats socket before
  and after each phase. The run requires one successful acquire per
  request, no cancellations and no connection churn for fixed pools. Blocked percentage
  counts acquisitions that encountered an empty pool. Wait per request
  divides their cumulative wait time by **all** requests, including those
  that acquired immediately. Overlapping waits can exceed wall time.
  The HTTP measurements include automatic commit.
* After each HTTP process stops, the runner recreates the table and
  launches an independent pgx client on the same two CPUs. Each worker
  acquires a connection, begins a transaction, inserts one unique record,
  checks the returned fields and waits for COMMIT. Each level warms up
  with 1,024 inserts and measures 16,384 more. The runner checks persisted
  counts at each level and compares the final count with successful
  statements and returned rows. Inspect `commits.csv` and `commit-audit.csv`.
  COMMIT timing includes scheduling and network delay. Explicit transactions
  add round trips, so use them only as a separate diagnostic.
* On macOS, `host.txt` records system-wide VM counters before each process
  pair, after HTTP and after the transaction probe. Inspect differences
  in Swapins and Swapouts and the page size, alongside memory pressure.
  The samples include other applications and can miss transient peaks.
* The PostgreSQL runners also sample Docker CPU, memory and I/O in
  `resources.log` throughout the series. On macOS a critical memory
  pressure reading blocks subsequent rounds and the final report.
  See [resource monitoring](../scripts/perf/tfb/README.md#resource-monitoring).

Choose a pool size using both throughput and tail latency on representative
hardware. Account for all application replicas sharing a database.

### Query execution and transaction latency

`make check-jethttp-query` checks the two execution paths on a disposable
PostgreSQL 16 instance. `make perf-jethttp-query` runs eight paired rounds
with 64 preopened connections, alternating 8 and 128 clients. Each profile
runs first twice per CPU placement. The same JetHTTP application handles
both profiles with read batching disabled.

* **pgx** uses the driver's normal statement cache, QueryRow and Exec.
* **binary** prepares five named statements at connection setup and uses
  pgconn through the same pgx pool. It encodes int4 and text explicitly
  and copies returned text before releasing the receive buffer. This
  benchmark adapter assumes a fixed schema and stable prepared statements.
  Setup time is excluded from both profiles.

Both profiles use the same parameterized SQL, request checks and database
settings. The runner checks SQL counts, returned rows and final state.
The separate transaction probe measures acquisition through COMMIT for
each insert. Its p99 includes pool wait, BEGIN, INSERT RETURNING and commit
acknowledgment. The probe excludes HTTP and connection release. Read the
per-method HTTP percentiles alongside the overall equal-count CRUD rate.
The experiment adds no database dependency to JetHTTP.

### Read path and pool contention

Run `make check-jethttp-read` for a disposable PostgreSQL smoke test.
`make perf-jethttp-read` compares four profiles in eight rounds on one
Docker host. Compare consecutive rows to isolate one change at a time.

| Profile | Open connections | Change |
|---|---:|---|
| pgx64 | 64 | Reference using the normal pgx API |
| binary64 | 64 | Named statements and binary parameters and results |
| read64 | 64 | Reuse the four-byte GET parameter buffer per connection |
| read80 | 80 | Raise the pool limit and preopen all 80 sessions |

Use `make perf-jethttp-read-grid` to check the pool effect independently
of the buffer experiment. This runs a separate 2 × 2 comparison of the
normal pgx and named binary paths at both 64 and 80 sessions. Compare
profiles within each run. Each run builds its own executable and starts
a fresh database.

The buffer belongs to the exclusively acquired connection. Each GET
overwrites all four bytes and executes the same parameterized SELECT.
The adapter copies returned text and closes the result before releasing
the connection. It never caches a result across requests.

The client measures 16,384 requests per phase after warmup. Every profile
occupies each position once per CPU placement and follows each other
profile once per placement. The 8-client and 128-client phases share a
pool. Their order reverses when CPU placement changes. The report shows
both the overall medians and paired changes for single GET requests.
The separate GET8 phase pipelines eight requests on one HTTP connection.
It does not contribute to the five-method CRUD rate.

Inspect pool wait, GET p99, server CPU per request, allocations and
transaction latency together. A shorter pool queue can shift work to
PostgreSQL and increase total latency. The fixed sizes are experimental
and apply to this single application instance. Allow headroom for other
clients when sizing all pools against a shared PostgreSQL server.

### Parser and in-memory diagnostics

XII matches the complete canonical JSON content-type line and parses
decimal content lengths in one bounded pass. Mixed-case backend fields
still use the case-insensitive matcher. Use
`go test -run '^$' -bench '^BenchmarkWriteHeader$' -benchmem ./internal/jethttp`
to isolate header parsing. Neither JSON decoding nor database work
is included in this microbenchmark.

Use `make perf-jethttp-adaptive` for eight alternating X/XII pairs. Supply
the local X source archive at `bin/perf/jet-XI/x.tar.gz` or set
`JETHTTP_X_ARCHIVE`. The expected SHA-256 is
`c915de2ed9886f75791b7afe214f8b8ae6d1c2489e65d2af250b6833a6834691`.
Both builds use polling, the same by-value handler and no read batching.
The small CRUD payloads exercise request scopes. They never trigger a
large frame trim. For a separate check of retained encoder capacity use
`go test -run '^TestAdaptiveFrameRetention$' -bench '^BenchmarkFrameRetention$' -benchmem ./internal/jethttp/tcp`.
The initial 64 KiB body precedes the timed loop. The benchmark then sends
small replies or inserts another large reply every four or sixteen turns.
`retained-B` reports final slice capacity, independent of RSS and GC pauses.

Run `make perf-jethttp-scope` to compare IX with XII in eight alternating
pairs. Supply the local IX snapshot at `bin/perf/jet-X/ix.tar.gz` or
set `JETHTTP_IX_ARCHIVE`. The expected SHA-256 is
`2ed75d6dc4f7380adb388cfbefcad771a4e080de507501c192dbec2a0b9f1db4`.
Run `go test -run '^$' -bench '^BenchmarkConnectionScopes$' -benchmem ./internal/jethttp/tcp`
to measure the cost of a complete sequence of dispatches on a fresh
cursor, including any unused IDs. Divide by the sequence length for
the cost per request. This microbenchmark excludes sockets and framing.

Run `make perf-jethttp-memory` to compare VIII with XII in eight alternating
pairs. Both use the public backend, polling on, batching off and the
original by-value JSON handler. The runner requires the local VIII archive
`bin/perf/jet-IX/viii.tar.gz` or `JETHTTP_VIII_ARCHIVE`, SHA-256
`851ff11b207708320b0ddd3127ed46a13ca37692a901777197dd3d747f69ee69`.
The archive is outside version control. Allocated bytes measure cumulative
allocation traffic divided by request count. They do not measure resident
memory. GC counts cover completed cycles during the five timed phases.
A cycle can span phases. Measure pause time separately.

Run `make perf-jethttp-json` with the current checkout alone to compare
`JSON(status, value)` with `JSON(status, &value)` on the same engine.
Run `make perf-jethttp-scratch` to compare two pointer-based handlers.
One allocates fresh input records. The other reuses them via `sync.Pool`
and clears them on every return. This works here because the store copies
the item and JSON encoding finishes before the records return to the pool.
Never reuse data that escapes to a caller or goroutine. All twelve entries
in the main comparison use fresh records and the by-value handler. Do not
attribute application-level savings to the HTTP engine. To check the cost
of just decoding and returning an item, use
`go test -run '^$' -bench '^BenchmarkJSONReply$' -benchmem -count=6 ./internal/jethttp/tcp`.

Run `make perf-jethttp-single` for eight paired rounds against the local
VII snapshot. Both builds use the public API with polling on and
`BatchReads` off. The same client, store, middleware settings and
CPU rotation apply to both. GET8 is a separate diagnostic even with
batching off. The baseline archive is `bin/perf/jet-VIII/vii.tar.gz`
or the path given in `JETHTTP_VII_ARCHIVE`. Its SHA-256 is
`40fda64188f397577d3aab66e082511a2be3f90c7faaa80cc6a635974bb1ba7a`.

Use the paired run to evaluate a change to JetHTTP. The cross-framework
run also applies the updated ID generation and polling helpers to other
adapters. A difference from a previous cross-framework run may reflect
the shared helpers or host conditions even if a router did not change.

Use `make check-jethttp-crud` to exercise all twelve configurations
without ranking them. Use `make perf-jethttp-inmemory` for four complete
rounds with reversed and rotated adapter order. The runner checks the
schedule, request counts and percentile order before producing a report.
The published IV snapshot uses a different protocol and stays separate.

* One executable contains the public JetHTTP server with batching off
  and on, ReadHTTP in mixed mode, Fiber, fasthttp, Gin, Echo, Chi,
  Gorilla Mux, Goravel with Gin, Laravel Go and net/http. All use the
  same memory store, JSON action, polling budget and generated request
  IDs. JetHTTP keeps the ID generator on the connection. The adapters
  use the same algorithm with pooled generators. Framework-specific
  routing, header handling and cancellation mechanisms still differ.
* All servers use Docker Linux loopback with separate client and server
  processes and disjoint virtual CPU sets (four and two). At each level
  everyone opens two warm pools of 8 or 128 sockets. Only one pool is
  active at a time. ReadHTTP serves GET directly with native batch writes
  enabled. A GET handoff fails the run. The first warm-up POST transfers
  each write socket permanently to net/http. Only the GET measurements
  isolate ReadHTTP. The CRUD score includes the standard server.
* The client validates status, IDs, headers and JSON and checks for 404
  after deletion. CPU and allocation counters are sampled over a separate
  socket outside the request loop. The benchmark has no application
  monitor, TLS, proxy, authentication provider or database.
* Each timed phase has 65,536 requests. GET8 sends eight pipelined GETs
  per client write. Latency runs from that write to each response.
  GET8 is always separate from the five-method CRUD score. Compare
  like phases on the same host and topology. Loopback rates are local
  measurements and do not predict throughput across physical servers.

For eight paired rounds against the local VI snapshot use
`make perf-jethttp-io`. XII enables `BatchReads` in this comparison.
Both builds use the same two-pool loopback client and workload.
The runner checks `bin/perf/jet-VII/vi.tar.gz` (or `JETHTTP_VI_ARCHIVE`)
against SHA-256
`ad1a1c27630f38ef96c6efc770fcdd9b4ac64d4d735435ad63607f0773e31eb7`.
The twelve-way comparison needs no private snapshots.

To track improvements and regressions across two full twelve-way runs,
use `python3 -B scripts/perf/crud/report.py NEW_DIR --previous OLD_DIR`.
This prints per-method median changes for both JetHTTP configurations
and ReadHTTP. It rejects incomplete schedules and differing module
manifests. For PostgreSQL it also checks both SQL audits and requires
identical recorded database settings. Match the host, power mode and workload manually. The optional
`syscw` column counts process-wide Linux write calls per window, including
the previous statistics reply. It is sampled outside the request loop.

Run `make check-jethttp` and `make perf-jethttp-backend` with Go 1.27.5,
Bash, Python 3, and local Linux Docker with cgroup v2 and six or more
virtual CPUs. The comparison requires the Git object for
[IV](https://github.com/DauletBai/shanraq.com/commit/360864860659c77f101a0e3c63ee7dd8373b9234).
It builds the original IV sources and this checkout against the same
application and client. Both use polling, anonymous requests and an
in-memory store. V adds strict JSON input checks, connection management
and the public constructor. No verifier, proxy, TLS or database is timed.
Eight pairs alternate the order and CPU placement. The report shows
medians and the median of paired changes, which may differ from the
percentage change between medians. Raw windows stay under bin/perf.

To isolate the cost of the request loop, run
`go test -run '^$' -bench '^BenchmarkBackend$' -cpu=2 -benchmem -count=4 ./internal/jethttp/tcp`.
This replays GET, PUT and DELETE with 128 workers and no kernel I/O.
DELETE only verifies the context and route and returns 204. It isolates
the cost of a bodyless request without the application's store or JSON
records. Use the TCP comparison for network throughput and latency.

The local `make perf-jethttp-cpu` comparison needs the unpublished V source
snapshot at `bin/perf/jethttp-v.tar.gz` or an absolute path in
`JETHTTP_V_ARCHIVE`. Its SHA-256 is
`27b72b776d04589e94e5df3bda61bd7c74fd4ba2dbd1e6476d0dfaf8ab4726a7`.
The runner verifies the snapshot before extraction. Each round uses equal
request counts for GET, POST, PUT, PATCH and DELETE in separate phases.
The combined rate is the harmonic mean of phase rates. CPU time,
allocated bytes and allocations per request use arithmetic means. Compare
latency percentiles separately for each method.
