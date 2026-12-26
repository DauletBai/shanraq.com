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

Shanraq Go builds JSON APIs and server-rendered websites on **[JetHTTP](docs/jethttp.md)**.
Render typed HTML with [Jet Templates](docs/template-engines.md) and stream text updates with the experimental [WebSocket listener](docs/websocket.md).

JetHTTP uses one HTTP/1.1 connection lifecycle and router. Choose the action
profile for CRUD or the browser profile for forms, sessions and file transfers. The root package uses only the Go standard library
without third-party Go modules.

[Website](https://shanraq.com/go) · [CLI](docs/cli.md) · [Architecture](docs/architecture.md) · [Benchmarks](docs/benchmarks/README.md) · [MIT](LICENSE)

The development CLI after RC5 supports [typed PostgreSQL resources and schema migrations](docs/cli.md#typed-resources-and-migrations).
Build the CLI and application from the same checkout to [filter queries and load related rows](docs/postgres.md#typed-queries-and-relations). Export development endpoints with [shnrq openapi](docs/cli.md#export-openapi).

## Start with JetHTTP

Use Go 1.27.5 or later. [RC5](https://pkg.go.dev/shanraq.com@v0.1.0-rc.5)
introduces JetHTTP and changes the handler API. Read the
[migration notes](docs/releases/v0.1.0-rc.5.md) before upgrading from RC4.
For the CLI, put `$(go env GOPATH)/bin` or your configured `GOBIN` on PATH.

```sh
go install shanraq.com/cmd/shnrq@v0.1.0-rc.5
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
and copy borrowed path bytes before retaining them. This tree adds
[PathString, ParamString and Clone](docs/jethttp.md#keeping-request-data)
after RC5.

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
and the [local Studio example](examples/websocket/). Existing socket integrations
need a new channel authorizer and a dedicated proxy route. Object storage still
requires a separate migration. Keep an existing release pinned until you have verified those paths.

Run `make check` for dependency checks, vet, tests with race detection and
report validation. See the [contributor guide](CONTRIBUTING.md) for the
database and Docker checks.
