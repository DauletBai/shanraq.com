# Shanraq architecture

Shanraq is a Go module for HTTP applications. Applications own their
configuration, domain rules, access policies, database connections and
shutdown sequence. Each package has a small entry point that can be used
independently.

Performance is a design constraint. Keep instrumentation optional, bound
memory use and measure the latency and allocations of common operations.
The [performance suite](performance.md) measures HTTP workloads, exercises
generated SQL handlers, profiles CPU and allocations, and compares changes
against a reference revision using the same harness.

## Where to start

| Task | Entry point |
| --- | --- |
| Build a native JSON API | [JetHTTP](jethttp.md), [book API](../examples/jethttp/main.go) and [server](../jethttp/jethttp.go) |
| Follow a request from the router to a response | [HTTP adapters](../http.go) and [server lifecycle](../server.go) |
| Trace native HTTP/1.1 reads and standard server handoff | [How readhttp.Server works](#how-readhttpserver-works) |
| Configure a release and shutdown | [Production guide](production.md), [configuration](../config/) and [Run](../run.go) |
| Package the framework and CLI | [Release guide](releases.md), [builder](../internal/release/) and [offline test](../scripts/test-release.sh) |
| Review HTTP security | [Security policy](security.md) and [middleware](../security/) |
| Trace requests and measure service health | [Observability](observability.md) and [monitor](../observe/) |
| Build an HTML page with a shared layout | [View parser and handlers](../view/view.go) |
| Inspect generated code | [CLI](../cmd/shnrq/main.go), [generator](../internal/scaffold/) and [templates](../internal/scaffold/templates/) |
| Explore versioned APIs | [API guide](api.md), [registration](../api/api.go) and [contract tests](../api/apitest/) |
| Coordinate replicas | [Distributed systems](distributed.md), [outbox](../distributed/outbox.go) and [listener](../distributed/run.go) |
| Stream live updates | [Real-time channels](realtime.md), [hub](../realtime/hub.go) and [live example](../cmd/site/realtime.go) |
| Trace CRUD requests | [Resource handlers](../resource/resource.go) and [memory store](../resource/memory.go) |
| Connect permissions, scheduled work and a worker | [Reports example](../examples/reports/reports.go) |
| Run the documentation website | [Site routes](../cmd/site/main.go) and [shared assets](../assets/) |

## Native JSON request flow

[JetHTTP](jethttp.md) owns a dedicated HTTP/1.1 listener. Its path is the
same for the first request and subsequent requests on a connection.

1. `jethttp.New` checks the host, authentication policy, limits and routes.
2. `Serve` admits sockets up to `MaxConnections`. The parser reads a bounded
   header and any JSON body. Unsupported framing closes the connection.
3. The in-flight limit covers authentication and action execution. Each
   action receives a request context and input. Copy borrowed path bytes
   before retaining them. Pass the context to the database.
4. The server frames the reply. Optional `BatchReads` groups eligible
   pipelined reads. Writes stay on JetHTTP as well.
5. `Shutdown` stops admission and drains replies up to the caller's deadline.

The server has no `net/http` handoff. See [migration](jethttp.md#move-an-existing-route)
for routing a subset of an existing application to a dedicated listener.

## Request flow

The following path applies to standard handlers and the ReadHTTP integration.

1. The application builds a standard HTTP mux and chooses the middleware order.
2. A generated registration function supplies a typed store and validator to
   `resource.Register`. New starters also pass that store and typed field
   accessors to `api.Register` to build the versioned routes and OpenAPI
   schemas together. Handwritten handlers can use the same mux directly.
3. Write requests are decoded into a separate input type. The server assigns
   the record ID. Validation returns field codes before the store runs.
4. The handler passes the request context to the store. Missing records map
   to 404. Other unexpected errors stay in the server log.
5. JSON and HTML adapters finish encoding before sending a successful status.
   Streaming endpoints can use a regular net/http handler directly.

The server accepts a cancellation context. The convenience function gives
active connections ten seconds to drain. Use `Serve` with a custom listener,
HTTP server and grace period when the deployment requires different timeouts.

## Rendering

The generated application embeds views and public files in the binary.
At startup, `view.Parse` parses the layout and partials, then clones the
base template for each page. This keeps page-specific blocks isolated.
`PublicPages` exposes simple pages under `views/pages/public/`. Other
pages use an explicit handler and a typed loader.

The documentation site uses `go/scanner` to highlight Go examples on the
server. CSS selects the light or dark palette. Shell commands stay plain.
Applications can use the shared theme independently of the documentation site.

## Typed GET routes

Start with one `shanraq.Mux` and pass it to `shanraq.Run` or `shanraq.RunTLS`.
A lookup that needs only a context and one path segment can use the
following registration in this checkout.

```go
type Item struct {
    ID string `json:"id"`
}
var mux shanraq.Mux
shanraq.GetJSON(&mux, "/items/{id}", func(ctx context.Context, id string) (Item, error) {
    return Item{ID: id}, nil
})
```

The callback receives the decoded segment and the request context,
including middleware values and cancellation. A literal path passes an
empty string. The root `/` matches only the root. Go's ServeMux handles
HEAD, method conflicts, redirects and route precedence. Successful lookups
return HTTP 200. Errors go to `shanraq.WriteError`. For headers, query
parameters, multiple segments or a different success status, register
`shanraq.JSON` with `mux.Handle` on the same router.

`Handler` and `Run` inspect the supplied router once at startup. A direct
`*shanraq.Mux` with typed routes gives both transports the same dispatch
plan. The plan keeps middleware intact and allows the monitor to pass its
context straight to a successful `GetJSON` lookup. The read server owns
the request and cancels its scope after dispatch.

The path index checks literal routes first on both typed and mixed routers.
A miss goes straight to ordinary dispatch, avoiding duplicate construction
of error or redirect handlers. A single wildcard uses a direct prefix
comparison. A second wildcard moves both prefixes into a map at startup.
Both transports require the same handler and pattern from Go's ServeMux.
A more specific path, host or HEAD route still takes precedence. The
monitor calls the application only after the security checks succeed.
Ordinary handlers, intervening middleware and paths with an explicit
`URL.RawPath` retain normal request dispatch. See the
[paired measurements](benchmarks/typed-lookup.md#mixed-routers) and
[request ownership rules](performance.md#monitored-lookup-allocations).

### How readhttp.Server works

The HTTP/1.1 engine for marked reads is [`readhttp.Server`](../readhttp/server.go)
in the `shanraq.com/readhttp` package. [`Run` and `RunWithMonitor`](../run.go)
choose the transport at startup. Applications can keep their existing
entry point, handlers and host policy. RC3 introduced the mixed path.

1. With the default configuration, a direct `*shanraq.Mux` containing a
   marked read, a numeric loopback listener and a host allowlist enable
   [`readhttp.NewMixed`](../readhttp/native.go). Its `(*Server).Serve`
   accepts connections behind a trusted local HTTP/1.1 proxy. Direct
   TLS and public listeners use Go's `http.Server` by default. In RC4,
   [explicit public mode](production.md#non-loopback-native-http)
   permits marked HTTP/1.1 reads on a separate network interface.
2. On a new connection the engine checks whether the complete first GET
   or HEAD header is buffered. It uses `http.ReadRequest` to parse that
   header and learns the exact wire layout of allowed fields. Subsequent
   reads can reuse that layout. Each request still goes through
   [`http.ServeMux.Handler` route selection](../internal/respond/lookup.go).
3. An eligible read runs on the native path even on an idle server. A
   request outside the contract hands the socket and unread bytes to
   `http.Server.Serve` before dispatch. The standard server owns that
   connection until close, even under heavy load. A new connection
   starts the decision again.

This design reuses Go's HTTP types, parser and router. The standard
server waits on an in-process listener while native reads run. Removing
that listener would leave writes, credentialed requests and general
handlers without their normal path on the same port. See the
[transport comparison](performance.md#mixed-http-transport) for how this
differs from Fiber's use of `fasthttp.Server`.

#### Routing and connection ownership

`GetBoundedJSON` adds eligibility to one typed registration. `Run` checks
the bind address, host policy and router at startup. The transport checks
the actual winning route before consuming any bytes. A mixture of marked
and unmarked routes is safe to serve on one port under the
[bounded callback contract](production.md#mixed-http-backend).

For [mixed loopback traffic](production.md#mixed-http-backend), the transport
first checks the buffered request against the same ServeMux. The resulting
match holds the router, typed handler and immutable wildcard value. The
monitor reuses it only for the same router after the host and origin checks.
A bare ServeMux may dispatch the verified typed handler directly when
it is the exact mux that selected the route.
Wrappers and other muxes always receive the request. The result expires
at the end of the request.

A connection can keep one literal path from route registration. An exact
byte match lets the next request borrow that immutable string. A query
string or a wildcard value always gets its own target storage. Every
eligible request still goes through route selection and policy checks.
Only an unexposed request can be reused on that connection. A miss passes
the original socket and all buffered bytes to Go's HTTP server through an
in-process listener. No extra port or proxy request is needed. Dispatch
commits to one transport even if the callback fails.

Independent connections run concurrently. One goroutine processes the
requests on each native HTTP/1.1 connection in order. Its monitor reuses
the response recorder after clearing it and selects a metrics shard once
per connection. The shard uses atomic counters because other connections
can share it.

The standard server's pooled recorders and the native server's serial
streams reserve random request IDs in the same way. Each starts with one
ID, then takes up to eight and finally up to 32 per refill. Each reservation
has one owner. A pooled recorder can retain unissued IDs and the decimal
response length, and clears all request and writer references before
reuse. Eligible requests store identity and cancellation in a single
one-use context slot. The slot keeps its ID after cancellation. A retained
context never points back to the reusable recorder.

For a single typed 200 response up to 4 KiB, the loopback writer copies
the encoder output directly into the outgoing HTTP/1.1 frame. It waits
until the handler returns before sending. Further writes or a late close
rebuild the framing with the final length. HEAD keeps its separate
length accounting. An incomplete write closes the connection.

Both `shanraq.GetJSON` and the experimental `readhttp.GetJSON` use the
[same route and encoder](../internal/respond/lookup.go). The latter
retains its configurable error policy. Only a deliberately mounted
`readhttp.PublicMux` can skip request construction on eligible direct
reads. An application route never opts into that shortcut implicitly.
See the [measurements and tradeoffs](benchmarks/unified.md).

## Developer tooling

The starter registers on [shanraq.Mux](../mux.go), which embeds the standard
ServeMux and records explicit patterns at startup. The [development
commands](cli.md#development-commands) run the application in separate
processes. File watching, the browser refresh script and development error
pages live in the CLI. The starter uses Go's standard server until
[the mixed transport conditions](#how-readhttpserver-works) are met.

## Generation boundaries

The CLI validates names and field types before creating files. A single field
list drives the Go declarations, positional parameters, scan order and DDL.
The compiler checks the store interface and Go types. Database constraints,
SQL semantics and schema drift require separate database tests.

Generated resource packages are editable starting points. The wiring command
sorts marked packages by name and emits constructor calls with go/format.
The only replaceable output is the generated wiring file. The generator
does not inspect application types at request time.

The memory store is intended for demos and tests. Its records must be
immutable. Listing a page sorts matching IDs while holding a read lock.
Use a persistent store for large datasets or multiple server processes.

## PostgreSQL and background work

PostgreSQL is the sole persistent backend. Explicit SQL gives applications
access to database features such as RETURNING, JSONB, advisory locks and
SKIP LOCKED. The generated store accepts either a database pool or a
transaction. This lets a resource write and its background job commit
atomically. A general-purpose ORM would introduce a second model for queries,
relationships and transaction boundaries. The current API keeps those
decisions in Go and SQL.

The [application guide](runtime.md) explains migration checksums, authorization,
worker leases, retry policy and schedule deduplication.

A queue job is claimed by one worker at a time. An outbox event has an
independent position per consumer group. A server can deliver each committed
event to its local SSE and WebSocket subscribers by running its own group.
Each topic serializes publication through one PostgreSQL row. Order is
defined within a topic. The notification contains no application data.

## Current limits

The application supplies its PostgreSQL driver and defines access policy.
The [accounts example](../examples/accounts/) shows a login UI for the
[session API](auth.md). Applications supply the encryption key, mail delivery
settings and any assisted identity recovery policy.
The framework has no hosted module distribution setup.
The local module replacement keeps development independent of external
services. No production throughput or latency targets have been measured.
