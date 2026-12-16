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
| Follow a request from the router to a response | [HTTP adapters](../http.go) and [server lifecycle](../server.go) |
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

## Request flow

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
pages live in the CLI. Production request dispatch stays in net/http.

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
