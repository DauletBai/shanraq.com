<p align="center">
  <picture>
    <source media="(prefers-reduced-motion: reduce)" srcset="assets/brand/readme-pulse-still.svg">
    <img src="assets/brand/readme-pulse.svg" width="100%" alt="Red Shan'raq logo with a heartbeat moving from left to right">
  </picture>
</p>

<h1 align="center">Shan'raq — Go, Rust and Blood</h1>

<p align="center">
  <a href="https://github.com/DauletBai/shanraq.com/releases">
    <img src="https://img.shields.io/github/v/tag/DauletBai/shanraq.com?include_prereleases&amp;sort=semver&amp;label=release" alt="Latest release tag, including release candidates">
  </a>
  <a href="https://go.dev/dl/">
    <img src="https://img.shields.io/github/go-mod/go-version/DauletBai/shanraq.com" alt="Required Go version">
  </a>
  <a href="https://github.com/DauletBai/shanraq.com/actions/workflows/ci.yml">
    <img src="https://github.com/DauletBai/shanraq.com/actions/workflows/ci.yml/badge.svg?branch=main" alt="Shan'raq CI on main">
  </a>
  <a href="https://pkg.go.dev/shanraq.com">
    <img src="https://pkg.go.dev/badge/shanraq.com.svg" alt="Go reference for Shan'raq">
  </a>
  <a href="LICENSE">
    <img src="https://img.shields.io/badge/license-MIT-2f855a" alt="MIT license">
  </a>
</p>

[Shan'raq Go](https://shanraq.com/go) · [Shan'raq Rust](https://shanraq.com/rust) · [Shan'raq Blood](blood/README.md)

Shan'raq Go builds JSON APIs and server-rendered websites on **[JetHTTP](docs/jethttp.md)**.
Render typed HTML with [Jet Templates](docs/template-engines.md) and stream text updates with the experimental [WebSocket listener](docs/websocket.md).

JetHTTP uses one HTTP/1.1 connection lifecycle and router. Choose the action
profile for CRUD or the browser profile for forms, sessions and file transfers. The root package uses only the Go standard library
without third-party Go modules.

[Website](https://shanraq.com/go) · [CLI](docs/cli.md) · [Architecture](docs/architecture.md) · [Compatibility](docs/releases/compatibility.md) · [Benchmarks](docs/benchmarks/README.md) · [MIT](LICENSE)

<p align="center">
  <a href="docs/jethttp.md">
    <img src="assets/brand/jethttp/jethttp.png" width="420" alt="JetHTTP — Go gopher flying a jet. Open the JetHTTP guide">
  </a>
</p>

## Try JetHTTP

With Go 1.27.5 or later, run the [book API](examples/jethttp/main.go) directly from RC9.
It uses one in-memory record and listens on your computer.

```sh
go run shanraq.com/examples/jethttp@v0.1.0-rc.9
```

In another terminal, try two book IDs. The example expects the host `example.test`.

```sh
curl -i -H 'Host: example.test' http://127.0.0.1:18082/books/42
curl -i -H 'Host: example.test' http://127.0.0.1:18082/books/43
```

Both requests reach the same handler. The first returns `200` with a title.
The second returns `404` with `"missing book"`. Press Ctrl+C in the first terminal to stop the server.

[Trace the request](https://shanraq.com/jethttp) · [Share first-run feedback](https://github.com/DauletBai/shanraq.com/issues/new?template=first-run.md)

## Optional development tools

You can use JetHTTP directly. The CLI generates editable application code
and runs separately from the server.

The RC9 CLI supports [typed PostgreSQL resources and schema migrations](docs/cli.md#typed-resources-and-migrations).
Use generated Go methods to [filter queries and load related rows](docs/postgres.md#typed-queries-and-relations). Export development endpoints with [shnrq openapi](docs/cli.md#export-openapi).

The CLI generates [protected CRUD services and a local admin preview](docs/application.md).
For persistent records, generate a [PostgreSQL admin panel](docs/application.md#run-a-postgresql-panel)
with [separate company workspaces](docs/application.md#separate-company-workspaces),
custom roles, authenticator sign-in, JSON import and export, and an activity log.
Use typed field rules and operation-specific permissions with a memory or PostgreSQL store.
For shared applications, [route each tenant to its own service and audit operations](docs/application.md#isolate-tenant-data).

[Compose a business workspace](docs/cli.md#compose-a-business-application)
from a [JSON blueprint](examples/orders/blueprint.json) with `shnrq compose`.
Connect multiple models to one PostgreSQL pool, manage team access and
set approval deadlines with backup reviewers. The CLI works independently
of the [Studio Desktop visual builder](https://shanraq.com/studio/desktop#business).

In the RC9 checkout, try [Order Desk](examples/orders/README.md).
Run `bash examples/orders/demo.sh` for a local PostgreSQL panel with
customers, reports, [multi-level approvals](docs/application.md#automate-approvals), deadlines and queued webhooks.

## Start with JetHTTP

Use Go 1.27.5 or later. [RC9](https://pkg.go.dev/shanraq.com@v0.1.0-rc.9)
improves JetHTTP connection handling and adds optional company isolation to composed workspaces. Read the
[migration notes](docs/releases/v0.1.0-rc.9.md) before upgrading from RC8.
For the CLI, put `$(go env GOPATH)/bin` or your configured `GOBIN` on PATH.

```sh
go install shanraq.com/cmd/shnrq@v0.1.0-rc.9
shnrq new library example.org/library
cd library
shnrq page about
shnrq resource books title:string
shnrq check
go run .
```

Visit [the page](http://127.0.0.1:8080/about). In another terminal, try the development store.

```sh
curl -H 'Content-Type: application/json' -d '{"title":"Go"}' http://127.0.0.1:8080/api/books
curl http://127.0.0.1:8080/api/books/1
```

The web starter embeds layouts, pages and assets. For JSON only, add
`--template api` to `shnrq new`. Both starters listen on IPv4 loopback.
Development data is anonymous and resets on restart. Production mode
omits demonstration resources. Configure a trusted proxy, authorization
and [persistent storage](docs/jethttp.md#generate-a-native-api) before exposing writes.

## Write an action

Import `shnrq "shanraq.com"`. Pass the request context into database calls
and copy borrowed path bytes before retaining them. Use
[PathString, ParamString and Clone](docs/jethttp.md#keeping-request-data) to take an independent copy.

```go
func version(ctx context.Context, in shnrq.Input) shnrq.Reply {
    return shnrq.JSON(200, "1.0")
}

var routes = []shnrq.Endpoint{
    {Method: "GET", Path: "/version", Handle: version},
}
```

Run `go run ./examples/jethttp` from this repository and try
`curl -H 'Host: example.test' http://127.0.0.1:18082/books/42`.
See the [complete server](examples/jethttp/main.go), [proxy contract](docs/jethttp.md#proxy-contract)
and [deployment checks](docs/production.md).

## Website and services

The [documentation site](cmd/site/) uses the [JetHTTP web profile](jethttp/web/).
It shares the TCP server and route matcher with the JSON profile and accepts
browser headers, cookies and bounded forms. Start it locally with `make run`.

See [authentication](docs/auth.md), [rate limits](docs/ratelimit.md),
[PostgreSQL](docs/postgres.md), [caching](docs/cache.md),
[metrics](docs/observability.md) and [file storage](docs/storage.md).

## Migration and checks

This source tree changes the handler API. Register actions explicitly.
Move browser sessions to [web routes](docs/auth.md#browser-sessions).
For real-time text feeds, try the experimental [JetHTTP WebSocket listener](docs/websocket.md)
and the [local WebSocket example](examples/websocket/). Existing socket integrations
need a new channel authorizer and a dedicated proxy route. Object storage still
requires a separate migration. Keep an existing release pinned until you have verified those paths.

Run `make check` for dependency checks, vet, tests with race detection and
report validation. See the [contributor guide](CONTRIBUTING.md) for the
database and Docker checks.
