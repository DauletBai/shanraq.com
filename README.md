<p align="center">
  <picture>
    <source media="(prefers-reduced-motion: reduce)" srcset="assets/brand/readme-pulse-still.svg">
    <img src="assets/brand/readme-pulse.svg" width="100%" alt="Red Shanraq logo with a heartbeat moving from left to right">
  </picture>
</p>
<p align="center"><strong>Shanraq.com — Web Framework</strong></p>

<p align="center">
  <a href="https://github.com/DauletBai/shanraq.com/actions/workflows/ci.yml"><img src="https://github.com/DauletBai/shanraq.com/actions/workflows/ci.yml/badge.svg?branch=main" alt="Shanraq CI on main"></a>
</p>

Shanraq Go is a web framework for JSON APIs, real-time services and
server-rendered websites. **[JetHTTP](docs/jethttp.md)** is its native
HTTP/1.1 server for bounded JSON APIs. Its parser and router handle
reads and writes on the same connection. Set request deadlines, limit
concurrency and check access before dispatching a CRUD action.

**JetHTTP preview · main branch** · [Run the book API](#start-with-jethttp) ·
[Compare in-memory and PostgreSQL workloads](https://shanraq.com/benchmarks#jethttp)

For HTML, streaming and existing Go handlers, use the [standard handler
path](#how-shanraq-serves-http). The `shnrq` CLI generates applications
on that path. The framework and CLI use only the Go standard library.

This repository hosts the Go framework and the shared Shanraq website.
The [ecosystem guide](docs/ecosystem.md) describes the separate [Shanraq Rust](https://github.com/DauletBai/shanraq-rust)
financial infrastructure prototype and how to preview the settlement walkthrough locally. See the [Rust HTTP comparison](https://shanraq.com/rust/benchmarks#cross) for generated JSON and payments through six adapters, including Shanraq Native and Shanraq Hyper.

**Release candidate · Go 1.27.5** · [MIT License](LICENSE)

[v0.1.0-rc.4](docs/releases/v0.1.0-rc.4.md) is for evaluation with disposable data.
Maintainers can [rehearse the candidate locally](docs/releases.md#rehearse-a-release-candidate).

[JetHTTP](#start-with-jethttp) · [RC4 quick start](#quick-start) · [Go API](https://pkg.go.dev/shanraq.com) · [CLI reference](docs/cli.md) · [Application guide](docs/runtime.md) · [Architecture](docs/architecture.md) · [Release kits](docs/releases.md) · [Contributing](CONTRIBUTING.md)

## Start with JetHTTP

Use Go 1.27.5 and a checkout of `main`. The RC4 tag predates JetHTTP.
Run the [book API](examples/jethttp/main.go) locally.

```sh
git clone https://github.com/DauletBai/shanraq.com.git
cd shanraq.com
go run ./examples/jethttp
```

In a second terminal, send the configured host name.

```sh
curl --http1.1 -i -H 'Host: example.test' http://127.0.0.1:18082/books/42
```

Expect HTTP 200 and `{"title":"A short history of Go"}`. Try `/books/43`
for a 404. Stop with Ctrl+C. This loopback example explicitly allows
anonymous requests. Before adding private data, read the
[access policy](docs/jethttp.md#access-control-and-request-data) and
[proxy contract](docs/jethttp.md#proxy-contract).

## Try one route in an existing Go app

Run `go get shanraq.com@v0.1.0-rc.4` in a Go 1.27.5 module. Import
`net/http` and `shanraq.com`, then register a handler on your existing
`*http.ServeMux`.

```go
type item struct {
    ID string `json:"id"`
}
mux.Handle("GET /items/{id}", shanraq.JSON(http.StatusOK, func(r *http.Request) (item, error) {
    return item{ID: r.PathValue("id")}, nil
}))
```

`GET /items/42` returns `{"id":"42"}`. To try it without starting a server,
run [two executable examples](example_test.go) from this checkout with
`go test -v -run '^Example(JSON|Decode)$' .`. They also show how to reject
unexpected JSON fields.
[Tell us where you got stuck](https://github.com/DauletBai/shanraq.com/issues/new?template=first-run.md).

## Try the shop

[Try Tea House in your browser](https://shanraq.com/examples/shop). This
walkthrough keeps demo orders in one tab. Choose a size, filter by category
and compare display currencies. Open Orders to review a receipt, buy again
or cancel. Open **Demo manager** below the cart to adjust stock or finish a
demo order and see its effect on sales. Try `TEA10` at checkout, complete
the order under **Sales**, then open **Orders** to see your points.
The generated store uses PostgreSQL and pgx.
Sign in as manager to edit photos, variants, discounts and storefront settings.
Use Go 1.27.5+, Bash and PostgreSQL tools with the Go binary directory on PATH.

```sh
go install shanraq.com/cmd/shnrq@v0.1.0-rc.4
shnrq new tea-house --template ecommerce
cd tea-house
bash demo.sh
```

RC4 includes promo codes, loyalty points, inventory alerts, sales reports,
itemized receipts, repeat purchases and cancellation before processing.
Open [Tea House](http://127.0.0.1:8091/), change quantities and place a demo order.
The launcher creates a disposable database and removes it when you stop the process.
See the [Docker option and checkout tests](examples/shop/README.md) or
[review the catalog on four Go frameworks](scripts/review/README.md).

## Install the release candidate

Check `go version` **in the empty directory where you will install the CLI**.
The version inside this checkout can differ because Go reads its go.mod.
Use Go 1.27.5 or later. On macOS or Linux, put the install directory on PATH
in the current shell.

```sh
go version
bin=$(go env GOBIN)
export PATH="${bin:-$(go env GOPATH)/bin}:$PATH"
```

```sh
go install shanraq.com/cmd/shnrq@v0.1.0-rc.4
shnrq new shop example.com/shop
cd shop
shnrq check
shnrq dev
```

The generated module pins the same version of Shanraq. Keep the Go module
cache available for offline checks. See the [release guide](docs/releases.md)
for offline ZIPs, verification and the checkout workflow.

## Quick start

Install Go 1.27.5 or later and Git. Run the documentation site locally
with the following commands. The examples work without a database.

```sh
git clone https://github.com/DauletBai/shanraq.com.git
cd shanraq.com
go run ./cmd/site
```

Open [Shanraq](http://127.0.0.1:8080/), [documentation](http://127.0.0.1:8080/docs),
[examples](http://127.0.0.1:8080/examples), or the [CLI reference](http://127.0.0.1:8080/cli).
Use Ctrl+K or Command+K to search documentation. The light and dark themes
follow your system preference until you select one in the header. The choice
is stored locally for each origin.

The [tea menu](http://127.0.0.1:8080/examples/catalog) and
[JSON API](http://127.0.0.1:8080/api/menu) use the same data. To run just the
catalog on another port, use `HTTP_ADDR=127.0.0.1:8090 go run ./examples/catalog`.
The [reports example](examples/reports/reports.go) shows how to combine
permissions, a queue worker and an hourly schedule.

Try [real-time orders](http://127.0.0.1:8080/examples/realtime) in two tabs.
Select the same city, use WebSocket in one tab and SSE in the other, and
send an order update. See the [real-time guide](docs/realtime.md) for
session permissions, reconnects, replay and load limits.

## Shanraq Studio

The [Studio overview](https://shanraq.com/studio) previews a separate commercial
desktop package. Developers can generate editable projects locally, review changes,
and include Shanraq Admin in new applications. AI assistance is optional and uses
the developer's own provider account. The developer or agency maintains the
delivered application, which runs independently of Studio.

The framework and `shnrq` CLI remain free under the MIT license. This repository
includes the public guides and screenshots. Studio itself is in internal preview
and distributed separately. [Join the waitlist](https://shanraq.com/studio/waitlist) for launch information.

Follow the marketplace walkthrough on the local documentation site.

- [Shanraq Store](http://127.0.0.1:8080/store) previews software and books. See the [catalog and order request guide](docs/store.md).
- [Studio Desktop guide](http://127.0.0.1:8080/studio/desktop) covers project setup, code review, optional AI and client handover.
- [Shanraq Admin guide](http://127.0.0.1:8080/studio/admin) covers employee access, seller approvals, reporting and recovery.

## Create an application

Open a second terminal in the framework checkout. These commands create
a new `shop` directory next to the checkout and start the app on port 8081.

```sh
go build -o bin/shnrq ./cmd/shnrq
export PATH="$PWD/bin:$PATH"
shnrq new ../shop example.com/shop
cd ../shop
shnrq page about-us
shnrq resource products name:string price_tiyn:int64 active:bool
shnrq check
shnrq dev -addr 127.0.0.1:8081
```

A **tiyn** is one hundredth of a Kazakhstani tenge (KZT). The example stores
prices as integers, so `{"price_tiyn":15000}` means 150.00 KZT. Use the minor
unit of your own currency when naming fields in other applications.

The CLI links the new module to the local framework through a `replace`
directive in the application's `go.mod`. You can build offline once the Go
toolchain is available. To create a project from another directory, run
`shnrq new -local /path/to/shanraq.com shop example.com/shop`.
Update the local path when moving the checkout to another machine.

Open [the generated page](http://127.0.0.1:8081/about-us). Edit
`views/pages/public/about-us.html` for the body, `views/layouts/base.html`
for shared markup, and `views/partials/header.html` for the header.
Save a file to rebuild and refresh the page. A successful restart clears
in-memory records. See the
[page and template guide](docs/runtime.md#html-pages) for typed loaders.

From another terminal, create a product and fetch the first page.

```sh
curl -i http://127.0.0.1:8081/api/products \
  -H 'Content-Type: application/json' \
  -d '{"name":"Tea","price_tiyn":15000,"active":true}'

curl 'http://127.0.0.1:8081/api/products?after=0&limit=20'
```

The first command returns HTTP 201 with the server-assigned ID.

```json
{"id":1,"name":"Tea","price_tiyn":15000,"active":true}
```

### Versioned APIs

Open the [API explorer](http://127.0.0.1:8081/api/docs) in the shop
application. The [documentation site demo](http://127.0.0.1:8080/api/docs)
uses a separate, disposable tea collection. Both explorers run locally.

```sh
shnrq openapi > openapi.json
curl -G http://127.0.0.1:8081/api/v1/products --data-urlencode 'filter[active]=true' -d 'sort=-price_tiyn&limit=10'
```

The versioned routes share the original store. Lists return `items` and
`next_cursor`. POST and PUT require all writable fields. Errors use
`application/problem+json`. Run `shnrq check` to exercise the generated
contract tests. See the [API guide](docs/api.md) for examples and upgrades.

### Original resource routes

| Method | Path | Result |
| --- | --- | --- |
| GET | `/api/products` | Ascending IDs after the cursor. Default limit 50, maximum 100. |
| POST | `/api/products` | Create a record and return it. |
| GET | `/api/products/{id}` | Fetch one record or return 404. |
| PUT | `/api/products/{id}` | Replace all writable fields. |
| DELETE | `/api/products/{id}` | Delete the record and return 204. |

Use lowercase names such as `products` and `price_tiyn`. The supported field
types are `string`, `int64` and `bool`. The generator reserves `id`. String
fields must contain non-whitespace text. Omitted numbers and booleans take
their Go zero values. Add domain rules such as nonnegative prices to `Validate`.

The generated API limits request bodies to 1 MiB. It rejects duplicate keys,
unknown fields, incorrect field casing, trailing JSON and a top-level null.
Validation errors have HTTP status 422 and include field codes.

```json
{"error":"validation_failed","fields":{"name":"required"}}
```

Use [typed validation rules](docs/runtime.md#validation) to check input and
optionally add localized messages alongside the field codes.

For PostgreSQL, see [pool limits, admission control, cursor pages and batch reads and writes](docs/postgres.md).
The generated repository accepts a shared connection pool or transaction.
For an externally managed PostgreSQL cluster, [primary discovery](docs/postgres.md#primary-discovery)
checks the writable server again inside each transaction. Use
`distributed.OnceOnCluster` to keep a command key and its writes together.

## Development commands

| Command | Purpose |
| --- | --- |
| `shnrq dev` | Rebuild on save and refresh browser pages on loopback |
| `shnrq doctor` | Check configuration, generated wiring, build and startup |
| `shnrq openapi` | Export the active OpenAPI 3.1.1 resource contract |
| `shnrq routes` | Print the actual HTTP patterns for the active environment |
| `shnrq check` | Run diagnostics, check formatting, run vet and execute tests |

Run these in a trusted generated application or the framework checkout
to work on the documentation site. See the [CLI guide](docs/cli.md#development-commands)
for supported files, development error pages and older starters.

Before switching traffic, run `shnrq ready https://app.example.com` from
any directory. The [deployment check](docs/cli.md#deployment-check)
can also verify the release ID on both probes. Build the CLI from this
checkout for this command. With two running releases and a trusted routing
adapter, [`shnrq rollout`](docs/production.md#blue-green-deployment) can
switch traffic, check the live route and automatically restore the previous
release if verification fails. Use [canary delivery](docs/production.md#canary-deployment)
with a compatible adapter to shift 5%, 25%, 50% and 100% of requests.
Each stage checks candidate traffic, error rate and p95 latency.
With a `canary-v2` adapter, [adaptive delivery](docs/production.md#adaptive-delivery)
also compares both releases and adjusts how long each stage runs.
For local process recovery, [`shnrq supervise`](docs/production.md#replica-recovery)
shares traffic among ready replicas of one release and replaces failed
processes with a bounded restart budget.
Across hosts, [`shnrq failover`](docs/production.md#host-failover) checks
each node over mutual TLS, withdraws unhealthy nodes and readmits them
after two successful probe pairs. Run gateways in separate failure domains.
Use [private cluster reports](docs/observability.md#cluster-reports) to
inspect admission, probe latency, replica restarts, PostgreSQL role changes
and unconfirmed commits without adding a public endpoint.

## HTTP security

New applications use [same-origin browser protections](docs/security.md)
and serve public files without directory listings. Generated CRUD routes
remain public until you add authentication and permissions. Review host,
TLS and request limits before deployment.

## Framework packages

| Package | Purpose |
| --- | --- |
| [jethttp](jethttp/) | [Native HTTP/1.1 CRUD, request context, middleware and limits](docs/jethttp.md) |
| [readhttp](readhttp/) | [Bounded reads with net/http handoff](docs/architecture.md#how-readhttpserver-works) |
| [shanraq.com](http.go) | HTTP lifecycle, middleware and typed JSON and HTML responses |
| [config](config/) | [HTTP settings, secret files and production startup](docs/production.md) |
| [security](security/) | [Browser protections, host policy, HSTS and static files](docs/security.md) |
| [validation](validation/) | Typed field rules and stable error codes |
| [view](view/) | Layouts, reusable partials and isolated page blocks |
| [distributed](distributed/) | [Transactional outbox, idempotency, cross-instance delivery and locks](docs/distributed.md) |
| [realtime](realtime/) | [SSE, WebSocket, private channels and replay](docs/realtime.md) |
| [api](api/) | [Versioned resources, OpenAPI explorer and contract testing](docs/api.md) |
| [resource](resource/) and [postgres](postgres/) | Typed CRUD, transactions and migration scripts |
| [auth](auth/) | [Accounts, sessions, roles and permissions](docs/auth.md), bearer tokens |
| [observe](observe/) | [Request IDs, structured logs, health checks and Prometheus metrics](docs/observability.md) |
| [ratelimit](ratelimit/) | [Per-user, API key and IP quotas in memory or PostgreSQL](docs/ratelimit.md) |
| [cache](cache/) | [Typed query results and public HTTP responses in memory or PostgreSQL](docs/cache.md) |
| [storage](storage/) | [Local and S3 uploads, image previews and expiring download links](docs/storage.md) |
| [mail](mail/) and [notification](notification/) | [Localized email, private inboxes and queued delivery](docs/notifications.md) |
| [queue](queue/) and [scheduler](scheduler/) | PostgreSQL jobs, retries and recurring work |
| [kz](kz/) | Optional language selection, validation translations and KZT formatting |

## Try browser sessions

Run `go run ./examples/accounts` and open [localhost:8082](http://localhost:8082/).
Create a disposable account, then try **Read reports** and **Open admin area**.
The member role grants access to reports. The admin route returns HTTP 403.
The demo keeps users in memory until the process exits.

Open **Two-factor authentication** to pair an authenticator app. Under
**Recovery email**, verify a disposable address using the local folder shown
in the form. The demo writes simulated messages there and never sends mail.
Use **Active devices** to sign out another browser and **Recent activity**
to review security events.

See the [authentication guide](docs/auth.md) for PostgreSQL setup, access
policies, authenticator enrollment and SMTP delivery.

## Measure an application

Run `go run ./examples/observe` and open [localhost:8085](http://localhost:8085/).
Send a slow request, simulate a panic and inspect the request ID in the
terminal. Compare liveness and readiness by pausing the sample dependency.

See the [observability guide](docs/observability.md) and
[HTTP benchmarks](docs/performance.md) for setup and measured overhead.

## How Shanraq serves HTTP

For a dedicated JSON backend, start `jethttp.New` with a `jethttp.Config`
and routes from `jethttp.Resource`. Its server owns the listener and
processes every request natively. [Port one route at a time](docs/jethttp.md#move-an-existing-route)
by routing at the proxy. There is no automatic switch to another parser.

### Existing applications and RC4

Use `shanraq.Run` with one `shanraq.Mux` for standard Go handlers. Register
[`shanraq.GetJSON`](docs/architecture.md#typed-get-routes) for ordinary
lookups. For fast, side-effect-free reads behind a trusted local proxy,
[`shanraq.GetBoundedJSON`](docs/production.md#mixed-http-backend) opts
individual routes into bounded HTTP/1.1 dispatch. The callback must bound
its work and keep encoded responses within 1 MiB.

The unified API arrived in RC3. The engine for these bounded reads is
[`readhttp.Server`](readhttp/server.go) in `shanraq.com/readhttp`.
On a numeric loopback listener with an explicit host allowlist and a
directly mounted mux containing a marked route, `Run` builds it with
[`readhttp.NewMixed`](readhttp/native.go). Your application keeps one
entry point. Traffic volume plays no role in the selection.

A first eligible `GET /catalog/42` can use the fast path. A cookie, an
authorization header or a write transfers the connection to Go's
`net/http` before the handler runs. Later requests stay there until the
connection closes. Direct TLS always uses Go's server. Non-loopback TCP
listeners also use it by default. [RC4](docs/releases/v0.1.0-rc.4.md) adds experimental
[`HTTP_PUBLIC_NATIVE=1`](docs/production.md#non-loopback-native-http)
for marked reads on an allowlisted HTTP/1.1 listener. Leave
`HTTP_PUBLIC_NATIVE` unset and set `HTTP_NATIVE=0` to force the standard
transport for comparison. See the
[request flow](docs/architecture.md#how-readhttpserver-works) and the
[deployment example](docs/production.md#mixed-http-backend).

For a bounded GET/HEAD backend behind a trusted local proxy,
`shanraq.RunReadOnly` uses the experimental `readhttp.Server` with the
same middleware. The optional `readhttp.PublicMux` router is designed
for public JSON lookups. Its fast path requires a direct mount without
middleware. All configurations belong to the same Go module.

## Test performance

The [22 December 2026 CRUD baseline](docs/benchmarks/jethttp-20261222/README.md)
compares 12 configurations at 8 and 128 active connections. At 128,
JetHTTP with batching off handled 387,041 operations/s in memory and
60,108 operations/s with PostgreSQL 16.14 and a pool of 64. Each number
is the median of four rounds on one Apple M2 running Docker on battery.
One operation is a single HTTP request. The five methods run in separate
phases. [See the two tables](https://shanraq.com/benchmarks#jethttp).

Run `make perf-jethttp-inmemory` and `make perf-jethttp-crud64` separately.
The [protocol](docs/jethttp.md#verify-locally) describes the handlers,
warm connections, validation and SQL checks.

[Compare ten HTTP configurations in Docker](https://shanraq.com/benchmarks#docker),
including both Shanraq transports, Fiber and standalone fasthttp. These
single-machine tests use separate client and server containers. See the
[measurement protocol](docs/performance.md#docker-cross-framework-benchmarks)
for hardware, CPU limits, latency percentiles and server profiling.

[Compare cold and warm HTTP benchmarks](https://shanraq.com/benchmarks)
for eight servers on Apple M2. Run `make perf-native` in a clean
checkout. It checks the HTTP contract, then measures Echo, Gin, Fiber,
Chi, Goravel, Laravel Go, net/http and Shanraq. This earlier GET ranking uses the
ReadHTTP result whenever both transports were measured. The transport
check compares `shanraq readhttp` (Shanraq’s engine on eligible reads)
with `shanraq net/http` (the same app forced onto Go's standard server).
The [transport notes](docs/performance.md#mixed-http-transport) explain
how the benchmark exercises `readhttp.Server` and Fiber's `fasthttp.Server`.
For [paired revision tests](docs/performance.md#high-concurrency-and-tail-latency)
use `make perf-bounded-pair` with a baseline that supports bounded routes.
Each [profile](docs/performance.md#mixed-http-transport) covers two JSON
routes, 36 rounds and 1, 8, 32 and 128 clients. Compare medians, ranges,
peaks, cold starts, latency and memory per request. The monitored profile
includes host checks, security headers, request IDs and metrics on every
server. The [basic profile](https://shanraq.com/benchmarks?sample=basic)
uses fresh request IDs and nosniff. The [earlier six runs](https://shanraq.com/benchmarks?sample=current)
and [Linux CI results](docs/benchmarks/current.md) use a different protocol.

Choose a measurement based on what you want to learn.

| Question | Command | What to inspect |
| --- | --- | --- |
| How long until the first response? | `make perf-cold` | [Process startup, TCP setup, first byte and validation](docs/benchmarks/cold-start.md) |
| How does mixed HTTP dispatch scale? | `make perf-native` | [Nine configurations at 1, 8, 32 and 128 clients in two matched GET profiles](docs/performance.md#mixed-http-transport) |
| Can a typed lookup avoid a request copy? | `PERF_BASE=60c8bd8 make perf-lookup-pair` | [Monitored GetJSON routes, cold and warm](docs/benchmarks/typed-lookup.md) |
| How much does a monitored request allocate? | `PERF_BASE=bfc0024 make perf-production-pair` | [Server allocations, bytes and p99 with host checks and request IDs](docs/benchmarks/production-transport.md) |
| What happens to the slowest requests? | `make perf-extreme` | [p99.99, server CPU and missed starts under scheduled load](docs/benchmarks/extreme-tail.md) |

These commands use the development branch. Record the commit with each run.

Use [`shanraq.RunReadOnly`](docs/production.md#read-only-http-backend) for
a dedicated GET/HEAD backend behind a trusted local reverse proxy.
Run `make perf-production` for [cold and warm TCP measurements](docs/performance.md#production-http-engine)
with host checks, request IDs and metrics enabled.

Run `make perf-parser` to [measure scanning and request creation](docs/performance.md#stage-x-request-parsing).
Run `make perf-lifecycle` to [measure loopback requests](docs/performance.md#stage-xi-request-lifecycle)
with and without cancellation observers.
Run `make perf-transfer` to check response sizes from 256 B to 256 KiB.
Use `PERF_BASE=ca56578 make perf-stability` to [compare loopback server revisions](docs/performance.md#stage-xii-http-throughput-and-stability)
with up to 128 clients, including throughput spread and worst p99 latency.

Use `PERF_BASE=a17c92b make perf-tail` to [measure p99 and p99.9](docs/performance.md#stage-xiii-high-concurrency-and-tail-latency)
on persistent TCP connections. Run `make perf-phases` to trace individual
stages of an HTTP request. For expensive handlers, consider an
[optional concurrency limit](docs/production.md#limit-expensive-handlers).
Use `make perf-adaptive` to [measure adaptive admission](docs/benchmarks/adaptive.md)
as downstream capacity changes.

Use `make perf-soak` to [profile sustained HTTP load](docs/performance.md#stage-xiv-sustained-load-and-latency-profiling).
Check missed requests, client scheduling delay, response latency and
server GC over five minutes. Replay the report offline with
`go run ./cmd/perf/soak -report bin/perf/soak.json`.

Run `make perf-scheduler` to [compare server execution budgets](docs/performance.md#comparing-execution-budgets)
while keeping the load generator at two Go execution slots. Use
[`observe.SchedulerProbe`](docs/observability.md#scheduler-delays) to
sample runnable waits in an application.

Run `PERF_BASE=dcdc57e make perf-transport` to [compare HTTP transfers](docs/performance.md#stage-xvi-network-io-and-http-transport)
over persistent TCP connections. Use `make perf-soak PERF_ARGS="-text -rate 20000 -windows 4"`
to check monitored 32 KiB string responses at a fixed arrival rate.

Run `PERF_BASE=a14e577 make perf-small` to compare [short responses](docs/performance.md#stage-xvii-small-responses-and-tail-latency)
in memory and over TCP. Use `make perf-soak PERF_ARGS="-json -rate 30000 -windows 6"`
to measure scheduled JSON requests, including missed starts and tail latency.

Run `make perf-network` to check HTTP/1.1 and HTTP/2 on loopback with
direct TLS and both reverse proxy backends. See [HTTP/2 multiplexing](docs/performance.md#stage-xx-http2-and-multiplexing)
for the cost of sharing sockets and [direct TLS measurements](docs/performance.md#stage-xxi-direct-tls-and-memory)
for allocations and tail latency. The [HTTP/2 scheduling experiment](docs/performance.md#stage-xxii-http2-tail-latency-and-scheduling)
separates worker backlog, dispatch delay and HTTP round trips. Compare
missed starts and generator CPU before choosing an early wakeup time.
The [stream contention study](docs/performance.md#stage-xxiii-http2-stream-contention-and-server-side-profiling)
shows how to measure handler overlap and inspect local server profiles
when short responses share a connection with large transfers.
Use [RunTLS or ServeTLS](docs/production.md#https-and-http2)
to serve HTTPS directly. Follow the [two-host Linux guide](docs/performance.md#stage-xviii-linux-network-and-production-benchmarking)
to move the load generator onto a separate private machine and compare
first connections, warm throughput, missed starts and TCP retransmissions.
Use the [connection reuse tests](docs/performance.md#stage-xix-tls-and-connection-reuse)
to distinguish full TLS handshakes from resumed sessions and count new
connections from the reverse proxy to the application.

For the [three-server comparison](docs/performance.md#focused-fiber-comparison),
run `make perf-fiber` from a clean checkout. Load `bin/perf/fiber.json`
with **Open local JSON** on the local `/benchmarks` page.

For public GET endpoints that only need a context and an optional path
value, see [PublicMux and the Fiber comparison](docs/benchmarks/public-routes.md).
`make perf-public` runs a separate local experiment with 1 to 128 clients.
The default router, middleware and application server stay unchanged.
If your trusted proxy pipelines HTTP/1.1 requests, see the
[write batching experiment](docs/benchmarks/pipeline.md) and run
`make perf-pipeline` to compare one and eight outstanding requests per connection.

Run `make perf-pair` to [compare two Shanraq revisions](docs/performance.md#compare-two-revisions)
offline. The report includes first-request time, process launch through first
response, steady-state latency, throughput and server allocations.

Run `make perf-routing` to [compare routing and memory use](docs/performance.md#http-routing-and-memory)
across revisions. Both builds run the same generated API and HTML route
with request monitoring, the default security policy and browser 404 handling.

Run `make perf-scale` to [measure concurrency and scalability](docs/performance.md#concurrency-and-scalability)
at 1, 8, 32 and 128 clients. Compare cold starts, warm throughput, tail
latency and allocations across two revisions.

Run `make perf-postgres-scale` to [measure database load](docs/performance.md#database-and-high-load-engineering)
with 1, 8 and 32 clients on a temporary PostgreSQL cluster.

Run `make perf-generated` to [measure generated JSON](docs/performance.md#generated-json-benchmarks)
offline. It builds the same application twice and compares handlers, cold
starts and warm HTTP requests for one record, a list and a versioned page.

Run `make perf` to measure local HTTP throughput and p50, p95 and p99
latency for text, JSON and templates. Open `bin/perf/current.json` in
the [report viewer](http://localhost:8080/docs#performance) with the docs
server running. Run `make perf PERF_ARGS="-compare-http"` to compare
Shanraq and net/http on the same JSON route using only Go's standard
library. Use `make perf-profile` to collect CPU and memory profiles.

The [performance guide](docs/performance.md) covers regression checks,
the isolated nine-server comparison and generated PostgreSQL workloads.

## Try rate limits

Run `go run ./examples/ratelimit` and open [localhost:8084](http://localhost:8084/).
Select **Send 8 requests**. A fresh quota allows five and returns HTTP 429
for three. Switch between Sam's two keys to compare **User** and **API key**.
Each quota recovers one request every two seconds.

The [rate limit guide](docs/ratelimit.md) covers middleware order, trusted
identities, memory capacity and shared PostgreSQL limits.

## Try caching

Run `go run ./examples/cache` and open [localhost:8083](http://localhost:8083/).
Select **Load report** twice to compare a miss and a hit. After ten seconds,
the handler renders again using the same one-minute query result. Select
**Clear tag** and **Send 10 requests** to see how many times the query runs.

See the [cache guide](docs/cache.md) for PostgreSQL setup and HTTP limits.

## Try file storage

Open **My files** in the [accounts demo](http://localhost:8082/) and upload
a small JPEG, PNG, PDF or UTF-8 text file. Files are private by default.
Try a temporary link in a private browser window. Deleting the file
invalidates its links. The demo removes test files on shutdown.

The [storage guide](docs/storage.md) covers owner permissions, upload limits,
PostgreSQL metadata and a private S3-compatible bucket.

## Send a notification

In the accounts demo, open **Notifications**, select English, Kazakh or
Russian and choose **Send sample**. Preview the email and mark the inbox
item as read. A verified demo address also receives a local `.eml` file.

To add a notification to a generated project, run these commands at its root.

```sh
shnrq notification report_ready
go test ./internal/notifications/report_ready
```

Follow the [delivery guide](docs/notifications.md) to connect the inbox,
PostgreSQL worker, scheduler and SMTP transport.

## What the generator owns

| File | How to change it |
| --- | --- |
| `main.go`, `main_test.go` | Edit startup, middleware, custom routes and tests directly. |
| `internal/products/resource.go` | Edit the input, model, validation and handler registration. Keep the first-line resource marker for automatic wiring. |
| `internal/notifications/<name>/` | Edit the typed input, translated text and HTML templates and rendering test. |
| `internal/products/postgres.go` | Edit the typed repository and parameterized queries together with the schema. |
| `internal/products/api.go` | Review the API columns and full input decoder. |
| `internal/products/json_gen.go` | Typed JSON response encoder. Update it with [`shnrq json products`](docs/cli.md#generate-a-json-encoder) in the current checkout. |
| `internal/products/resource_test.go` | Extend the creation and contract tests. |
| `migrations/*.up.sql`, `*.down.sql` | Review the SQL before applying it. Create additional migrations for later changes. |
| `seeds/*.sql` | Review or replace development data before first use. |
| `routes_gen.go` | Generated constructor calls. Rebuild with `shnrq wire` or `go generate ./...`. |

Run resource commands from the application root. Existing resource directories
are never replaced. Wiring is deterministic and uses explicit constructors.
There is no runtime service registry. The `wire` command only regenerates `routes_gen.go`.

## Write a handler without the CLI

A handler is an ordinary `http.HandlerFunc`. The following code can live
inside the application's route setup.

```go
type Greeting struct {
    Message string `json:"message"`
}

mux.Handle("GET /hello/{name}", shanraq.JSON(http.StatusOK,
    func(r *http.Request) (Greeting, error) {
        return Greeting{Message: "Hello, " + r.PathValue("name")}, nil
    },
))
```

Use `shanraq.Chain` for middleware, `shanraq.Decode[T]` for bounded JSON
requests, and `shanraq.HTML` for a pre-parsed template. Return a
`*shanraq.Problem` for a public 4xx error. Unexpected failures are logged
through `log/slog` and return a generic 500 response.

## Persistence and deployment

See the [production guide](docs/production.md) for release builds, the
`-check` flag, environment settings, secret files, systemd and shutdown.
The generated app and documentation site require `HTTP_ALLOWED_HOSTS`
when `APP_ENV=production`. The generated app omits demo CRUD routes in this mode.

In development the generated application uses a process-local store. Data disappears
on restart. The routes have no authentication or access control. Keep the
development server local until you add the policies required by your app.

PostgreSQL is the only persistence target. The CLI generates parameterized SQL
and typed repositories without a runtime ORM. Run `shnrq migrate` and
`shnrq seed` to print separate, transactional SQL scripts. Review the
[database instructions](docs/runtime.md#postgresql) before applying them.

Supply a configured and verified `*sql.DB` from the application, then replace
the whole development-only registration block with an authorized
registration using `registerPostgres(mux, db, service)`. The application owns
the connection pool and closes it after shutdown. Go's standard library
provides `database/sql` and does not ship a PostgreSQL driver. The framework does
not bundle a driver.

The compiler checks the generated Go interfaces. Validate the SQL against the
database as part of integration testing. A down migration drops the generated
table and its data.

## Optional Kazakhstan support

Import `shanraq.com/kz` for KZT display and language selection. `kz.Tenge(15000)`
returns `150 ₸` without floating-point conversion. `kz.Language(r)` recognizes
`kk`, `ru` and `en` from the `lang` query parameter or weighted
`Accept-Language` preferences, with Kazakh as the fallback. `kz.Localize(w, r)`
also sets response headers. The package includes validation messages for all three languages. Applications supply other translations.
The default example and generated projects use English.

## Development

Run the same checks as [GitHub Actions](https://github.com/DauletBai/shanraq.com/actions/workflows/ci.yml)
from the framework checkout.

```sh
make audit
make test-dev
make test-production
make test-release
make test-realtime
make test-postgres
make test-repositories
make test-distributed
make bench
make perf-ci
```

- `make check` checks formatting and the module graph, runs `go vet`, builds
  all packages and runs the Go tests with the race detector. The CLI tests
  also generate and test a separate application.
- `make audit` includes `make check`, checks library dependencies and writes
  the public API reference and statement coverage to `bin/audit/`.
  It requires at least 90% statement coverage in each of `distributed`,
  `queue` and `mail`. SMTP tests run on loopback with a local TLS certificate.
  See the [framework quality audit](docs/quality.md) for results and open risks.
- `make test-dev` checks CLI diagnostics, route output, live reload and recovery from broken code.
- `make test-realtime` checks 128 simultaneous SSE and WebSocket connections.
- `make test-production` exercises a generated release binary on loopback, including SIGTERM.
- `make test-postgres-failover` rehearses physical replication, loss of the primary,
  promotion and recovery with disposable PostgreSQL instances.
- `make test-release` builds the native CLI kit twice, compares checksums and tests a generated app offline. Run `make release` in a clean framework checkout for all six [release kits](docs/releases.md).
- `make test-postgres` requires Bash and the PostgreSQL server tools
  `initdb`, `pg_ctl` and `psql` on your PATH. Run it as a regular user.
  It starts a temporary cluster on a private Unix socket, checks migrations,
  seed data, rollback, concurrent claims, lease recovery, retries and inbox isolation, then
  removes the cluster.
- `make test-repositories` exercises generated queries, sessions, tokens,
  shared cache invalidation and job delivery against a second
  disposable cluster. A temporary Go module uses pgx v5.13.0 and needs
  Go proxy access on a cold cache. Use `make bench-postgres` for repeated
  read and write benchmarks.
- `make test-distributed` uses the same disposable driver setup to check
  delivery across replicas, process failure and a PostgreSQL restart.
- `make bench` measures in-memory search, routing, JSON and HTML response allocations,
  and the cost of HTTP instrumentation.
  The optional `make compare-http` runs an isolated comparison with Chi and Echo.

- `make perf-ci` compares HTTP throughput and tail latency with the first
  parent commit using the same workload on both builds.

CI runs the checks and internal benchmarks on every push and pull request. Use **Run workflow**
in the Actions tab to trigger them manually.
