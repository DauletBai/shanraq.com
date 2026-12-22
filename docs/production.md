# Production readiness

For the JetHTTP preview, start with the [proxy contract](jethttp.md#proxy-contract)
and [listener limits](jethttp.md#operational-limits). Configure a private
listener directly in Go. The generated service settings below apply to
`shanraq.Run` and do not configure JetHTTP.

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

## Verify a release

Use a CLI and starter generated from the current checkout. Supply a unique,
public build identifier. The generated Makefile accepts letters, digits,
periods, underscores, colons and hyphens. The label is embedded at build
time and appears on both probe responses. Omitting it keeps the header absent.

```sh
RELEASE_ID=build-42 make release
APP_ENV=production HTTP_ALLOWED_HOSTS=app.example.com HTTP_ADDR=127.0.0.1:8090 bin/server
```

From a second terminal, target the candidate instance directly before
sending it traffic.

```sh
shnrq ready -host app.example.com -release build-42 -json http://127.0.0.1:8090
```

Proceed only on exit code zero. For a pool, check each instance separately.
A successful request through a load balancer can reach any replica. Verify
the artifact digest separately. A probe label is a claim from the process.
The command only reads probes. Your deployment system controls traffic
and rollback. See the [CLI reference](cli.md#deployment-check) for timing.

Existing applications can use `shnrq ready` without a label if they already
serve the standard Shanraq probes. To support `-release`, set the same
`X-Shanraq-Release` header in both handlers before writing the response.

## Blue-green deployment

Use `shnrq rollout` to move traffic between two running, labeled releases.
Keep enough capacity for both, share session state and use schema changes
that both versions can read. Keep jobs idempotent. Rolling back a route
does not undo writes, messages or migrations.

1. The CLI requires two consecutive successful probe pairs on the candidate.
   It checks the previous instance directly and through the visitor route.
   Each probe must carry its expected release ID. The optional `-smoke`
   check requests a representative page on all three origins. Pick a cheap
   GET with no side effects. It checks the status only.
2. The adapter moves new requests to the candidate. Existing requests stay
   on their original upstream. The CLI checks the visitor route immediately,
   waits up to 500 ms between rounds and checks again at the end of the
   observation window. Each HTTP request has a two-second timeout.
3. A failed routed check, an uncertain switch or an interruption during
   observation triggers recovery. The CLI checks the old instance again,
   requests the inverse switch and verifies the previous visitor route.
   Recovery has a separate 20-second budget, including after SIGINT or
   SIGTERM. A process crash or SIGKILL requires external reconciliation.

| Outcome | Operator action |
| --- | --- |
| `promoted` | Verify production metrics. Drain the old instance before stopping it. |
| `rejected` | No change by this rollout. Investigate preflight checks or a route conflict. |
| `rolled_back` | Previous route verified. Investigate the candidate before retrying. |
| `manual_intervention` | Keep both running. Inspect the route and both instances before taking further action. |

Only promotion exits zero. The command never stops either process.
Monitoring ends when the command exits. Check every ingress separately
when one URL does not represent the entire fleet. A failure between
samples can still affect requests. The CLI cannot replay them.

### Switch adapter contract

Provide an absolute path to a trusted executable. The CLI runs it directly
with two arguments, the expected active release ID followed by the desired
ID. The adapter inherits the process environment. Map IDs to known upstreams
and use the provider's atomic compare-and-swap operation. Serialize deployments
per route from preflight through recovery. Use unique release IDs and reject
stale changes. Keep connections to the previous upstream alive until drained.

Exit 0 once routing has changed. Exit 3 only if no mutation occurred.
Other failures, including the 10-second adapter timeout, leave the result
uncertain. Recovery uses the same executable with the IDs reversed.
Make changes synchronous and ensure timed-out operations cannot apply later.
If the previous instance fails its checks, the CLI leaves the route alone
and reports `manual_intervention`.

### Local rehearsal

Run `make test-production` from the checkout for an automated rehearsal.
To try it manually on macOS or Linux, start two new starter builds in
separate terminals. Use the same application directory and different
output paths.

```sh
# Terminal 1
RELEASE_ID=v1 make release OUT=bin/blue
APP_ENV=production HTTP_ALLOWED_HOSTS=app.example.com HTTP_ADDR=127.0.0.1:8091 bin/blue

# Terminal 2
RELEASE_ID=v2 make release OUT=bin/green
APP_ENV=production HTTP_ALLOWED_HOSTS=app.example.com HTTP_ADDR=127.0.0.1:8092 bin/green
```

In a third terminal, run the following from the framework checkout.
The example listens on loopback. Its switch adapter talks to the proxy
over a private Unix socket. The route resets to v1 on restart.

```sh
make build
go build -o bin/bluegreen ./examples/bluegreen
export SHANRAQ_ROUTE_SOCKET="$(mktemp -d)/route.sock"
bin/bluegreen &
router=$!
bin/shnrq ready -host app.example.com -release v1 http://127.0.0.1:8090
bin/shnrq rollout -from v1 -to v2 -host app.example.com \
  -current http://127.0.0.1:8091 -candidate http://127.0.0.1:8092 \
  -switch "$PWD/bin/bluegreen" -smoke / -observe 10s -json \
  http://127.0.0.1:8090
```

For a rollback rehearsal, stop the green process during observation.
Expect `rolled_back` and a nonzero exit. Check v1 with `shnrq ready`.
After testing, stop the proxy with `kill "$router"`, wait for it to exit
and stop any remaining test processes.

## Canary deployment

Build the two releases and start the [local proxy](#local-rehearsal) on
v1. Use the following command **instead of** the single switch. Keep a
separate request stream running through the front end. For an automated
test with local traffic and an idle-route rollback, use `make test-production`.

```sh
bin/shnrq rollout -canary -from v1 -to v2 -host app.example.com \
  -current http://127.0.0.1:8091 -candidate http://127.0.0.1:8092 \
  -switch "$PWD/bin/bluegreen" -smoke / -observe 30s \
  -min-requests 20 -max-errors 1 -max-p95 500ms -json \
  http://127.0.0.1:8090
```

Each weight (5%, 25%, 50%, 100%) starts a fresh sample. During mixed
traffic, both release IDs are valid at the front end. The CLI also
checks the candidate directly. At 100% only the candidate ID is accepted.
The CLI samples cumulative candidate metrics about every two seconds and
at the end of each window. Once the minimum sample is reached, exceeding
either limit triggers recovery. Low volume at the end of the window,
missing or inconsistent metrics and failed probes also trigger recovery.
Use thresholds that reflect the service's error and latency budgets.
These are absolute limits. The CLI does not estimate the old release's
performance or compare the two statistically.

### Canary adapter contract

Only enable this mode on an adapter implementing the following arguments.
Use the same 10-second command timeout and exit codes as the single switch.

```text
canary-v1 FROM TO ID ACTION PERCENT
```

The CLI generates a fresh 32-character hexadecimal ID for each rollout.
Validate both releases and the ID atomically. Reject competing owners and
ordinary switches during a rollout. Reject out-of-order or duplicate steps.

| Action | Required behavior |
| --- | --- |
| `step` | Start at 5 from the expected active release, then advance to 25, 50 and 100. Reset metrics on each transition. |
| `stats` | Verify ownership and weight. Print exactly `ID PERCENT REQUESTS ERRORS P95_MS` on stdout, at most 256 bytes. |
| `commit` | Accept 100 only. Make the candidate the sole active release and release ownership. |
| `abort` | Accept 0 from the current owner. Restore the previous release and release ownership. |

Count completed candidate requests, including HTTP 5xx responses and proxy
failures. Exclude readiness, liveness and synthetic checks. Use nonnegative
decimal integers. Report nearest-rank p95 in milliseconds rounded up, at
least 1 for a nonempty sample and 0 for an empty sample. Attribute late
completions to their original window. Long-lived streams can delay or
escape measurement. Monitor them separately.

The loopback example distributes **requests**, without session affinity.
It uses a separate counter for probe paths and the `shnrq-probe/1` user
agent. Clients can set that header themselves. Production adapters should
identify synthetic traffic at a trusted ingress and persist ownership.
If the controller dies, reconcile the route before starting another
deployment. The example logs the ID to stderr. After checking that v1
is healthy and the controller has stopped, an operator can run
`bin/bluegreen canary-v1 v1 v2 "$ID" abort 0` with the same socket and ID,
then verify v1 through the front end. A failed recovery requires manual
inspection. No traffic checks continue after promotion.

## Adaptive delivery

Use the [adaptive CLI flags](cli.md#adaptive-rollout) to compare completed
requests from two releases at the same ingress. The local proxy supports
both protocols. In the canary rehearsal, replace `-canary` with `-adaptive`.
Run `make test-production` for a short local rehearsal of both modes.

At 5%, 25% and 50%, the CLI evaluates candidate and baseline traffic from
the same stage. At 100% it reuses the final baseline sample from 50%
because the previous release no longer receives new requests. A missing
baseline, invalid sample or counter reset triggers recovery.

| Condition | Decision |
| --- | --- |
| Candidate reaches its minimum and exceeds an absolute limit | Start recovery immediately at that sample, even if the baseline is sparse |
| Both samples reach the minimum and the relative allowance is exceeded | Start recovery, even when both releases meet the absolute limits |
| Mixed stage, at least double the minimum for each release, no errors on either and candidate p95 no higher than baseline | Advance at the first qualifying check after half a window |
| Sufficient data within all limits | Advance at the end of the window |
| Either sample too small | Continue sampling for up to one more window, then recover if still insufficient |

At 100% the CLI always observes at least one full window before committing.
With the default 30 seconds, a successful mixed stage takes roughly
15–60 seconds. Probe and adapter calls add overhead. Traffic weights
always follow 5%, 25%, 50% and 100% in sequence.

These rules compare aggregate observations. Different endpoints, cache
warmup and uneven traffic can skew the comparison. Use representative
traffic, choose a sample minimum appropriate to the error budget and
monitor individual operations separately. At the default minimum of
20 requests, one error already represents 5%.

### Adaptive adapter contract

Use the same actions, release checks, ownership and exit codes as
[canary-v1](#canary-adapter-contract), with `canary-v2` as the first
argument for every action, including recovery. Reject protocol changes
while a deployment is active. For `stats`, print exactly eight fields.

```text
ID PERCENT REQUESTS ERRORS P95_MS BASELINE_REQUESTS BASELINE_ERRORS BASELINE_P95_MS
```

Both triples are cumulative within the stage and exclude synthetic probes.
Reset both on each step. At 100% return `0 0 0` for the baseline triple.
The CLI selects the saved comparison sample. For manual recovery of an
interrupted v2 rehearsal, confirm that v1 is healthy and the controller
has stopped, then use `bin/bluegreen canary-v2 v1 v2 "$ID" abort 0` and
verify the visitor route.

## Replica recovery

Use [`shnrq supervise`](cli.md#supervise-a-release) to keep several processes
of a single release behind one loopback origin on a trusted host. In the
[local rehearsal](#local-rehearsal), keep the two build commands and replace
the two server invocations with the following commands in separate terminals.

```sh
shnrq supervise -host app.example.com -release v1 -listen 127.0.0.1:8091 "$PWD/bin/blue"
shnrq supervise -host app.example.com -release v2 -listen 127.0.0.1:8092 "$PWD/bin/green"
```

The router still owns release weights and rollback. Each supervisor
distributes requests round-robin across its own ready processes.
Keep the binary at each path immutable. Build a new release at a new path.
Use a shared durable store for sessions and data, allow for a connection
pool per process and run migrations separately. Keep scheduled work safe
across replicas. Place a trusted TLS proxy in front and preserve the Host.

The supervisor starts the executable directly under its own account with
the current working directory and inherited environment. It sets
`APP_ENV=production`, `HTTP_ALLOWED_HOSTS` to the selected host,
`HTTP_ADDR=127.0.0.1:0`, `HTTP_DRAIN_DELAY=0s` and
`HTTP_SHUTDOWN_TIMEOUT=10s`. Each process must emit the standard production
JSON `listening` event on stdout within ten seconds. The OS assigns the port.

| Event | Action |
| --- | --- |
| Two consecutive successful health and readiness pairs with the expected release | Admit the process or return it to rotation. |
| A failed probe | Withdraw immediately. Keep probing. Readiness failures alone never trigger a restart. |
| Three consecutive health failures, startup failure or process exit | Stop the failed child if needed, then spend one replacement attempt. |
| No ready processes | Return HTTP 503 with `Retry-After: 1` while recovery continues. |
| Restart budget exhausted | Quarantine that slot for the life of the supervisor. If all slots are quarantined, exit with an error. |

Each probe has a two-second timeout. By default each slot can retry after
1, 2, 4, 8 and 16 seconds. The delay doubles up to 30 seconds. A minute of
consecutive successful checks restores the slot's original budget. Investigate
`replica quarantined` events and correct the cause before restarting the
supervisor. Apply restart limits to any outer service manager as well.

A request in flight at failure can still fail. The supervisor never resends
it to another replica. On SIGTERM the listener drains for up to ten seconds
before children receive a termination signal. Allow another eleven seconds
for graceful child exit on Unix. A child that cannot be signaled or misses
the deadline is killed. Use an OS service manager for the entire process
group and separate hosts for host-level failover.

## Host failover

Deploy the same labeled build in at least two independent failure domains.
Each host runs its own supervisor. Each gateway checks every host directly
and distributes traffic round-robin among eligible hosts. Gateways share
no writable state. A partition can leave them with different healthy sets.

1. Give each node its own server key and certificate covering its private DNS
   name or IP. Give each gateway a client key and certificate. Use separate
   dedicated trust roots for these two roles. Every client trusted by the
   node's CA can connect. Limit that CA to authorized gateways.
2. On node A, bind the supervisor to its private interface. Repeat on node B
   with its own address and identity. Restrict access to the gateway hosts.

```sh
shnrq supervise -host app.example.com -release v1 -replicas 2 \
  -listen 10.0.1.10:8443 -cert node-a.pem -key node-a.key \
  -ca gateways-ca.pem "$PWD/bin/blue"
```

3. Run the [gateway command](cli.md#failover-across-hosts) on at least two
   independent ingress hosts. Each node URL sets the TLS name. The forwarded
   HTTP Host remains `app.example.com`. The gateway and supervisor use mutual
   TLS 1.3 and load PEM files at startup. Rotate one instance at a time.
4. Put a redundant load balancer in front of the ingress hosts. Route each
   ingress to its local gateway. Preserve Host and use `GET /readyz` with
   that Host to remove an ingress that has lost all nodes. A lone gateway
   or a lone external load balancer is a single point of failure.

Both probes must return the expected release and JSON twice in succession.
The pair shares a two-second deadline. The first failed check removes the
node. A recovering node returns automatically after two good pairs. If dialing
fails before a connection opens, a bodyless GET or HEAD can use one other
ready node. Writes, protocol upgrades, HTTP error responses and failures
after connection establishment never trigger this fallback. An in-flight
request can still fail. Use application-level idempotency for retries.
Size the surviving hosts for the full load.

| Gateway endpoint | With eligible nodes | Without eligible nodes |
| --- | --- | --- |
| `GET /healthz` | 200 | 200 while the gateway is alive |
| `GET /readyz` | 200 | 503 |
| Application routes | Forward to an eligible host | 503 with `Retry-After: 1` |

Use separate gateways per release when combining this with `shnrq rollout`.
The rollout adapter controls release weights. Failover never promotes a
candidate or restarts a remote process. Plan database failover, fencing,
shared sessions and storage independently. Health checks cannot prevent
conflicting writes to independent databases during a partition.
For a replicated PostgreSQL database, wire [primary discovery](postgres.md#primary-discovery)
into application readiness and transactions.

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

## Mixed HTTP backend

Use one `shanraq.Run` or `shanraq.RunWithMonitor` with a direct
`*shanraq.Mux` for all routes. Behind a trusted HTTP/1.1 reverse proxy,
mark individual short, side-effect-free reads with `GetBoundedJSON`.
The callback signature and error handling match `GetJSON`.

```go
var mux shanraq.Mux
shanraq.GetBoundedJSON(&mux, "/catalog/{id}", func(ctx context.Context, id string) (Item, error) {
    ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
    defer cancel()
    return catalog.Find(ctx, id)
})
shanraq.GetJSON(&mux, "/orders/{id}", loadOrder)
mux.HandleFunc("POST /orders", createOrder)
return shanraq.Run(ctx, cfg, &mux)
```

Load `cfg` with `config.LoadHTTP()`. Match the host forwarded by your proxy.

```sh
export APP_ENV=production
export HTTP_ADDR=127.0.0.1:8080
export HTTP_ALLOWED_HOSTS=example.com
unset HTTP_NATIVE HTTP_PUBLIC_NATIVE
```

| Setting | Effect |
| --- | --- |
| Both flags unset | Only marked reads on a numeric loopback listener with an explicit host allowlist qualify. An unmarked route hands the connection to Go. |
| `HTTP_NATIVE=0` | Force `net/http` for the entire application. In Go set `StandardHTTP: true`. |
| `HTTP_NATIVE=1` | Compatibility mode for applications where **all** typed lookups meet the bounded contract. Requires numeric loopback. In Go set `NativeHTTP: true`. |
| `HTTP_PUBLIC_NATIVE=1` | Experimental [non-loopback mode](#non-loopback-native-http) for marked reads. Leave `HTTP_NATIVE` unset. |

With automatic dispatch, `shanraq.Run` can start a [`readhttp.Server`](../readhttp/server.go)
using [`readhttp.NewMixed`](../readhttp/native.go). The server accepts TCP
connections and passes ineligible traffic to the same application's
`http.Server`. The startup field `native=true` means the listener accepts
eligible reads.
There is no load threshold. Even the first eligible request can take this
path. A cookie or Authorization header hands the entire connection to
Go's standard server, where it stays until close, regardless of traffic.
Public listeners, a wrapped router and direct TLS or HTTP/2 retain Go's
server in automatic mode. An existing application with ordinary `GetJSON`
routes keeps its current behavior. Host checks, security headers, request
IDs and metrics run on both paths.

* Use bounded dispatch only for side-effect-free callbacks that finish quickly and
  always return at most 1 MiB of encoded data, including on HEAD. An
  oversized response can close the socket. Shanraq never retries a callback.
  Bound downstream work explicitly. Native socket deadlines are about
  15 seconds, and a peer disconnect does not cancel an active callback.
* Keep TLS termination, request framing validation and access control at
  the trusted boundary. Native requests require a complete buffered HTTP/1.1
  GET or HEAD with a simple path and no body. Only Host, User-Agent,
  Accept, Accept-Encoding and Accept-Language qualify. The header block
  must match byte for byte after the first request. Keep any headers
  your application relies on, including authentication and proxy metadata.
* A partial header, a changed field, a cookie, a write or an ordinary
  handler transfers the socket to `net/http` before dispatch. Subsequent
  requests on that socket stay there. Both paths apply the same host
  checks, request IDs and metrics. They share a limit of 512 open sockets.
* Test with the headers your proxy actually sends. Check first-response
  latency, memory per request and sustained throughput separately. Set
  `HTTP_NATIVE=0` and restart to return to the standard transport.

### Non-loopback native HTTP

RC4 adds an experimental option for a container or a separate
backend host. Use a trusted network and terminate TLS at the edge.
A Host allowlist does not authenticate clients. Restrict ingress to your
proxy or test driver. A wildcard address listens on every interface.

```sh
export HTTP_ADDR=0.0.0.0:8080
export HTTP_ALLOWED_HOSTS=example.com
unset HTTP_NATIVE
export HTTP_PUBLIC_NATIVE=1
```

Set `config.HTTP.PublicNativeHTTP` for the same behavior in Go. Use
`Run` or `RunWithMonitor` with a direct mux and at least one
`GetBoundedJSON` route. Startup rejects a missing host list, a hostname
in place of an IP, conflicting transport flags, a wrapped router, direct
TLS or read-only mode. The same host checks and monitoring cover both
paths. The first native probe uses the server header timeout (5 seconds
by default). After transfer Go applies its own timeouts. Batch writes
remain disabled. Direct `readhttp.Server`, `NewMixed`, `NewNative` and
`RunReadOnly` retain the loopback restriction.

The public listener reads ahead up to 2 KiB per socket. A request line
and headers that do not fit in that window, or arrive only in part, pass
to `net/http` with all buffered bytes. The standard server then handles
the rest of the connection. Its header limit still applies. Check typical
proxy headers and query lengths when estimating native coverage.

[Run the two-container check](performance.md#two-container-http-check)
before enabling this option. To roll back, unset `HTTP_PUBLIC_NATIVE`,
set `HTTP_NATIVE=0` and restart.

### Follow one connection

Assume the proxy sends the configured Host, keeps the same HTTP/1.1
connection open and sends a complete header block for each read.

| Request in order | Server handling the request | Reason |
| --- | --- | --- |
| `GET /catalog/42` | `readhttp.Server` | A marked lookup with only eligible fields qualifies immediately. |
| `GET /catalog/42` with a session cookie | `net/http` | The engine transfers the socket and buffered bytes before calling the handler. |
| `GET /catalog/43` without a cookie | `net/http` | Go owns the connection for the rest of its lifetime. |

A fresh connection can use the native path again. A first `POST /orders`
or an unmarked `GET /orders/42` goes directly to Go. Keep authentication
checks in your application. A transport decision never grants access.
The [engine walkthrough](architecture.md#how-readhttpserver-works) traces
the first parse, route selection and connection handoff.

See the [transport benchmarks](performance.md#mixed-http-transport) and
[request ownership rules](architecture.md#typed-get-routes).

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

### Adapt to a shared service

For short routes that compete for the same service, share one limiter.
Start with a measured target and a ceiling that the service can sustain.

```go
reports := shanraq.NewAdaptiveLimit(shanraq.AdaptiveOptions{
    Min: 4, Max: 16, Target: 40 * time.Millisecond,
    Queue: 8, MaxWait: 10 * time.Millisecond,
})
mux.Handle("GET /reports", reports.HTTP(listReports))
mux.Handle("GET /reports/{id}", reports.HTTP(showReport))
```

For a side-effect-free typed lookup, attach the limit at registration.
The following example assumes `findItem` takes a context and a string
and returns an item and an error.

```go
mux := new(shanraq.Mux)
catalog := shanraq.NewAdaptiveLimit(shanraq.AdaptiveOptions{
    Min: 2, Max: 16, Target: 20 * time.Millisecond,
    Queue: 8, MaxWait: 5 * time.Millisecond,
})
shanraq.GetBoundedJSONWithLimit(mux, "/items/{id}", catalog, findItem)
mux.Handle("GET /search", catalog.HTTP(search))
mux.Handle("GET /readyz", ready)
```

Pass the mux directly to `Run`. Wrapping the entire mux disables automatic
native selection. The lookup remains eligible for the same transport as
`GetBoundedJSON`. Both transports and the ordinary search handler draw
from one budget, including after a connection moves to `net/http`.
Idle sockets consume no slots. The lookup holds its slot through the
callback and JSON encoding, releasing it before error rendering or a
buffered readhttp socket flush. A full queue or an expired wait skips
the callback. A disconnected native peer may still consume a slot until
the handler returns, so bound downstream work independently.

The limiter starts at Min. It measures handler execution from admission
to return, excluding queue time. Every 32 eligible completions it lowers
the limit by a quarter (rounded down, at least one slot) if eight or
more exceed Target. It adds one slot if at most two exceed Target and
at least 16 finish with all slots occupied. Other windows leave the
limit unchanged. Work already admitted can finish after a reduction.
Panics, canceled requests and stale samples from a previous limit do
not train the next window. The limiter does not inspect response status.

Set both queue fields to zero for immediate rejection. Otherwise the
queue admits waiters in arrival order. A full queue or expired wait
returns the same 503 response as the fixed limit. Keep MaxWait below
the client timeout. Set separate deadlines on downstream calls.
`reports.Stats()` returns the current limit, active and waiting counts,
plus cumulative rejections and expired waits. Use separate instances
for unrelated services. Exclude streaming and readiness routes.

The default server does not install this middleware. Check the
[adaptive benchmark](benchmarks/adaptive.md) before enabling it.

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
| HTTP_PUBLIC_NATIVE | 0 | Opt into [marked non-loopback reads](#non-loopback-native-http) with an explicit host list. |
| HTTP_NATIVE | unset | [Automatic dispatch](#mixed-http-backend) for marked reads on allowlisted loopback listeners. Set 0 to force net/http or 1 for all eligible typed reads. |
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
verifies the demo API is absent, switches between two live releases,
drains the candidate to trigger rollback and verifies both probes.
It also stops one replica, checks continued service and replacement,
then exercises quarantine with a mismatched release.
The host rehearsal uses two local process trees. It records HTTP statuses
during withdrawal, checks service after each switch, restores a host at
its original address and verifies readiness when all hosts disappear.
Repeat a controlled outage in staging to validate the actual network and ingress.
When available, systemd-analyze checks the unit with the test executable
substituted. This test does not install or start a system service.
