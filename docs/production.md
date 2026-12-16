# Production readiness

Use this guide for a new `shnrq` application or the Shanraq documentation
site. The starter serves embedded pages, public assets and probes. In
production it leaves demo resource routes, the [API explorer](api.md)
and the OpenAPI download unregistered. An application
owner must connect persistent stores and authorize access before exposing
those endpoints. Review handwritten routes separately.

## Build and check

Run these commands in the **generated application** directory.

```sh
make release
export APP_ENV=production
export HTTP_ALLOWED_HOSTS=app.example.com
export HTTP_ADDR=127.0.0.1:8090
bin/server -check
bin/server
```

The release target runs vet and tests, then builds a single binary with
CGO disabled and build paths trimmed. The framework checkout referenced
by the local `replace` directive must be present at build time. A temporary
Go workspace keeps that checkout path out of the module build metadata.
Record the framework revision alongside the release. Build on
the target platform or cross-compile after running tests on the host.

```sh
make check
GOOS=linux GOARCH=amd64 make build OUT=bin/server-linux-amd64
```

For the documentation site, build `./cmd/site` from the framework checkout.
Both binaries support `-check`. It validates the environment and constructs
the routes and embedded views without opening a port. It does not check DNS,
port availability, proxy configuration, external stores or unused credentials.

From a second terminal, verify the running process.

```sh
curl -fsS -H 'Host: app.example.com' http://127.0.0.1:8090/healthz
curl -fsS -H 'Host: app.example.com' http://127.0.0.1:8090/readyz
```

## HTTPS and HTTP/2

When the application owns the HTTPS endpoint, `RunTLS` applies the same
host checks, response headers, request monitoring, drain delay and
shutdown timeout as `Run`. Pass your routes directly. Set `HTTP_ADDR` to
the listening address and include any non-default port in the host list.

```go
func runHTTPS(ctx context.Context, routes http.Handler) error {
    cfg, err := config.LoadHTTP()
    if err != nil {
        return err
    }
    pair, err := tls.LoadX509KeyPair("cert.pem", "key.pem")
    if err != nil {
        return err
    }
    return shanraq.RunTLS(ctx, cfg, routes, &tls.Config{
        Certificates: []tls.Certificate{pair},
    })
}
```

Import `context`, `crypto/tls`, `net/http`, `shanraq.com` and
`shanraq.com/config`. A missing TLS configuration or certificate
source returns an error before listening. For certificate rotation
use `GetCertificate` or `GetConfigForClient`. Keep certificates and
keys immutable while in use.

For a pre-bound listener or custom stream limits, pass the complete
handler (for example, `shanraq.Handler(cfg, routes)`) to `NewServer`.

```go
func serveHTTPS(ctx context.Context, ln net.Listener, h http.Handler) error {
    server := shanraq.NewServer(h)
    server.HTTP2 = &http.HTTP2Config{MaxConcurrentStreams: 64}
    return shanraq.ServeTLS(ctx, ln, server, "cert.pem", "key.pem", 10*time.Second)
}
```

Go negotiates HTTP/2 or HTTP/1.1 with the client. The example allows
64 concurrent streams per HTTP/2 connection. Size the limit for your
workload and bound shared resources such as database pools separately.
Use the request context to stop work when a client cancels a stream.
If `server.TLSConfig` supplies certificates, pass two empty paths.
`ServeTLS` owns the listener, closes it on setup failure and drains
requests on cancellation up to the grace period.

When a reverse proxy terminates TLS, it can multiplex client requests
and forward them over HTTP/1.1 to the loopback Read backend. See the
[Linux comparison](performance.md#stage-xxi-direct-tls-and-memory).
Keep an existing proxy if you depend on its certificate management,
traffic routing or access policies.

## Read-only HTTP backend

Keep `shanraq.Run` as the default for general HTTP traffic. For a separate
read service, bind a numeric loopback address such as `127.0.0.1:8081` or
`[::1]:8081`. Register only handlers with bounded work and no side effects.
The experimental engine rejects methods other than GET and HEAD. It cannot
enforce what the handler does internally.

```go
func serveCatalog(ctx context.Context, catalog http.Handler) error {
    cfg, err := config.LoadHTTP()
    if err != nil {
        return err
    }
    return shanraq.RunReadOnly(ctx, cfg, catalog)
}
```

Import `context`, `net/http`, `shanraq.com` and `shanraq.com/config`.
Use a signal-aware context and register readiness with `observe.ReadyUntil`.
Set `APP_ENV=production` and list the exact forwarded Host values in
`HTTP_ALLOWED_HOSTS`, including ports where applicable.

1. Keep TLS termination, request framing checks and hop-by-hop header
   removal at the trusted local proxy. Forward origin-form HTTP/1.1 requests.
   Any local client can reach the socket. Authenticate private routes.
2. Start with a small fraction of read traffic. Check GET, HEAD and a
   disallowed Host. Expect identical lengths for GET and HEAD, no HEAD
   body and HTTP 421 for a disallowed Host. Keep requests within 16 KiB
   and response bodies within 1 MiB. Budget for 512 open sockets by default.
3. On cancellation, allow `HTTP_DRAIN_DELAY` for traffic to move away.
   The listener then closes, idle connections stop and active handlers
   have `HTTP_SHUTDOWN_TIMEOUT` to finish. A timeout forces socket closure
   and request cancellation. Handlers must respect their contexts.
4. To roll back, route reads to the existing standard server before stopping
   the read service. Leave uploads, streaming, upgrades and writes on the
   standard server throughout.

See [protocol limits](performance.md#experimental-readhttp-server) and
[production benchmarks](performance.md#production-http-engine).

Allow up to 4 MiB per Read server for cleared idle large body buffers.
Budget separately for active responses and per-connection buffers.
HEAD still runs the handler and enforces the 1 MiB limit. Read counts
the full length and keeps at most 512 bytes for content type detection.
Set the content type before writing to avoid even that copy.
See [HTTP transport measurements](performance.md#stage-xvi-network-io-and-http-transport)
and [the mixed workload](performance.md#stage-xiii-high-concurrency-and-tail-latency)
for latency and memory measurements.

## Limit expensive handlers

`shanraq.LimitConcurrency(n)` accepts up to `n` simultaneous handler
calls in one process. A nonpositive limit panics during setup. The
middleware is optional and works with both HTTP servers.

```go
// Both routes draw from the same eight slots.
reports := shanraq.LimitConcurrency(8)
mux.Handle("GET /reports", reports(listReports))
mux.Handle("GET /reports/{id}", reports(showReport))
mux.Handle("GET /readyz", ready)
```

Use an independent limit for each constrained resource. A full group
returns HTTP 503 with a JSON error, `Retry-After: 1` and
`Cache-Control: no-store` immediately. The slot lasts until the handler
returns or panics. Background jobs and the subsequent buffered TCP write
are outside the limit. It does not reserve capacity across replicas.
Choose a value from measurements of the downstream resource and leave
health probes outside the group. Keep request authentication and the
production monitor outside the limiter when they must apply to rejections.

Count 503 responses separately from successful requests. A lower p99
during overload can simply reflect rejected work. Use a
[PostgreSQL gate](postgres.md) if database work needs a bounded wait
queue. Use per-caller rate limits to control request frequency.

## HTTP settings

`config.LoadHTTP()` reads the process environment once. Unset variables
receive defaults. Empty or malformed values fail startup. No dotenv files
are read. Restart with updated settings to apply changes.

| Variable | Default | Meaning |
| --- | --- | --- |
| APP_ENV | development | Either development or production |
| HTTP_ADDR | 127.0.0.1:8080 | Listen address with a numeric port. Port 0 requests an available port |
| HTTP_ALLOWED_HOSTS | Unset | Comma-separated literal hosts, including any explicit ports. Required in production |
| HTTP_ACCESS_LOG | 0 | Enable JSON request logs with 1 or true |
| HTTP_DRAIN_DELAY | 0s | Time to keep serving traffic after readiness fails. Set this to cover upstream probe propagation |
| HTTP_SHUTDOWN_TIMEOUT | 10s | Positive deadline for active HTTP connections after the drain delay |

Use a hostname or bracketed IPv6 address in the host list. Include the Host
sent by probes and preserve the intended Host at the proxy. A mismatch
returns 421. Keep the HTTP listener private and terminate HTTPS at your
reverse proxy. See [HTTP security](security.md) for HSTS and host policy.
The starter logs JSON to stdout and excludes successful access logs by default.

## Credentials

Load required credentials explicitly in `run` before the `-check` branch.
Prefer a private file supplied by the deployment secret manager. See the
[OWASP guidance on secret distribution](https://cheatsheetseries.owasp.org/cheatsheets/Secrets_Management_Cheat_Sheet.html).
Keep the files outside the source tree and the embedded public filesystem.

```go
password, err := config.LoadSecret("SMTP_PASSWORD")
if err != nil {
    return err
}
mailer.Password = password.Reveal()
```

Provide exactly one of `SMTP_PASSWORD_FILE` (a trusted regular file path)
and `SMTP_PASSWORD` (a direct value). The limit is 64 KiB. Empty values
and NUL bytes fail. File input loses one trailing LF or CRLF. Spaces and
direct values are preserved. Errors omit paths and values. The Secret
type redacts direct fmt, slog and JSON output. A string returned by
`Reveal` has no redaction. Never log that string or a client configuration
containing it. Plan credential rotation and restart instances deliberately.

## Lifecycle and existing applications

New projects use the following pattern. Import `shanraq.com`,
`shanraq.com/config` and `shanraq.com/observe`. Use a lifetime context
cancelled by SIGINT or SIGTERM. Register probes once.

```go
cfg, err := config.LoadHTTP()
if err != nil {
    return err
}
mux := http.NewServeMux()
mux.HandleFunc("GET /healthz", observe.Health)
mux.HandleFunc("GET /readyz", observe.ReadyUntil(ctx, time.Second, db.PingContext))
// Add authorized application routes here.
return shanraq.Run(ctx, cfg, mux)
```

Omit the database check for a static application. Pass a plain mux to
`Run`. It applies the host policy, browser protection and monitor once.
Use `shanraq.Handler(cfg, mux)` to test the same stack or run a custom
server. When constructing `config.HTTP` by hand, provide `AllowedHosts`
in production. An empty production host list causes `Handler` to panic
at construction and `Run` to return an error before listening.
Existing `ListenAndServe` and `Serve` callers keep their lifecycle.
Upgrading a checkout does not rewrite previously generated main files.

1. Cancellation makes `/readyz` return 503 and cancels dependency probes.
   During the optional delay, `/healthz` stays healthy and traffic continues.
2. [HTTP shutdown](https://pkg.go.dev/net/http#Server.Shutdown) closes the
   listener and waits for active requests. On timeout Shanraq closes the
   remaining HTTP connections and reports an error.
3. Stop and join workers before closing shared pools. Manage hijacked
   connections separately. Give the process manager more time than both
   intervals combined, including time for application cleanup.

## Linux deployment

The generated `deploy/server.service` is an optional systemd example.
It assumes a dedicated unprivileged `shanraq` user and group, a read-only
application tree and an HTTPS proxy on the same host. Review the service
unit before installation. Set the real host in `deploy/server.env.example`
and install the edited settings as `/etc/shanraq/server.env`. The unit sets
`APP_ENV=production`. Keep that setting out of the override file.

Install the reviewed binary as `/opt/shanraq/server` and the unit as
`/etc/systemd/system/shanraq.service`. Keep both owned by the administrator.
The service user needs read and execute access. Grant explicit writable
directories if the application needs local storage. The unit runs
`-check` before starting. Adjust
[TimeoutStopSec](https://man7.org/linux/man-pages/man5/systemd.service.5.html)
when changing shutdown budgets.

Before switching traffic, verify host checks, readiness and a representative
request through the proxy. Keep the previous binary and its configuration
available for rollback. Stage compatible schema migrations separately and
verify a backup restore before destructive changes. Review [database
operations](runtime.md#postgresql) and [access control](auth.md).

## Multiple application instances

Apply the [distributed migration](distributed.md#installation) before
starting consumers. Assign stable group names and budget an extra dedicated
session for each LISTEN loop. Monitor group lag, retained event rows and
idempotency key growth. Include these tables in backups. Test catch-up
before pruning or retiring a group. Cancel consumer contexts and wait for
their loops to exit before closing database pools or local live channels.

## Release tests

Run `make test-production` from the framework checkout. The test generates
a disposable app with a resource, builds it, checks host restrictions,
verifies the demo API is absent, sends SIGTERM and observes both probes.
When available, systemd-analyze checks the unit with the test executable
substituted. This test does not install or start a system service.
