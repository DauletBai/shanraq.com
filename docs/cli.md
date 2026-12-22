# shnrq CLI reference

To try native JSON CRUD on `main`, run `go run ./examples/jethttp` from
the framework checkout. See the [JetHTTP guide](jethttp.md) for the request
and response. RC4's `shnrq new` generates an application using standard Go handlers.

Check `go version` from an empty directory first. Go may select a different
toolchain inside an existing module. If the CLI reports an older local
toolchain, put Go 1.27.5 or newer on PATH and run `go version` again.
Use `command -v shnrq` and `shnrq version -json` to confirm the binary in use.

Install the candidate from any directory with `go install shanraq.com/cmd/shnrq@v0.1.0-rc.4`.
Put the Go binary directory on PATH. New applications pin the installed version
in go.mod and record its checksums in go.sum. Keep the local module cache
available. After moving an app to a new machine, run `go mod download` once
before using offline development commands.

Alternatively, build the CLI in the Shanraq checkout. These commands add it to the current
shell's PATH.

```sh
go build -o bin/shnrq ./cmd/shnrq
export PATH="$PWD/bin:$PATH"
shnrq help
shnrq version
```

Run `shnrq version -json` from any directory to inspect the version, revision,
local modification flag, Go build version and target OS and architecture.
Local builds report `dev` and use Git metadata when available. An empty
revision means the build carried no revision information. The
[release guide](releases.md) covers versioned kits and SHA-256 checks.

## Create an application

```sh
shnrq new ../shop example.com/shop
cd ../shop
```

The first argument is a new directory. The second is the application module
path. When built locally or used from a ZIP, the generator copies the Go version from the framework and writes a
local `replace` directive for `shanraq.com`. When working outside the
checkout, pass `-local /path/to/shanraq.com` before the directory name.

Run `make release` in the generated directory to test and build
`bin/server`. See [production readiness](production.md) for configuration,
deployment files and `bin/server -check`.

Run the remaining project commands from the application root.
`shnrq ready`, `shnrq rollout`, `shnrq supervise` and `shnrq failover` accept targets from any directory.

## E-commerce starter

The [README on pkg.go.dev](https://pkg.go.dev/shanraq.com#section-readme) covers the latest published module.

RC4 includes itemized receipts, repeat purchases, cancellation before
processing, inventory alerts, sales reports, promotions and loyalty points.
From an empty workspace, run

```sh
shnrq new ../tea-house --template ecommerce
cd ../tea-house
bash demo.sh
```

Set a custom module with `shnrq new shop example.org/shop --template ecommerce`.
The CLI generates a standalone app with its own server, routes, tests, public
assets and PostgreSQL migrations. A local build links to the checkout.
Managers can edit products, variants, photos, discounts and storefront settings.
For **Promotions**, member rewards, **Inventory** and **Sales**, use a CLI built from main
or run `make review-shop` in the checkout. Set low-stock alerts for each
variant and review completed sales over 7, 30 or 90 days.
The launcher needs Bash and PostgreSQL tools. Its first build needs pgx in
the module cache or network access. Use the [shop guide](../examples/shop/README.md)
for persistent data and the [browser preview](https://shanraq.com/examples/shop)
for a quick, tab-local walkthrough. The standard starter's development and
wiring commands below do not apply to the shop.

## Development commands

Run these commands in a trusted project. They build and execute local
application code with your permissions. From the framework root they
target the documentation site. Local builds prefer the original Go installation.
Portable kits use `go` and `gofmt` on PATH when GOROOT is unset. The CLI disables
workspaces, automatic toolchain switching and module downloads. Install application dependencies
separately when needed.

```sh
shnrq doctor
shnrq routes
shnrq check
shnrq dev -addr 127.0.0.1:8090
```

### Local server

Open the URL printed by `shnrq dev`. The front server uses `HTTP_ADDR`
(default `127.0.0.1:8080`) or the explicit `-addr`. Use port 0 to pick
an available port. The command rejects production mode and non-loopback
addresses. Keep the original Host in any configured host list.

The CLI checks file sizes and modification times every 300 ms. It groups
nearby changes and rebuilds the application in a temporary directory.
It watches Go and module files, templates, SQL, HTML, CSS, JS, JSON, SVG,
text and public files inside this module. Hidden files, nested modules,
symlinks, bin, vendor, secrets and node_modules are skipped. Restart the
command after changing the environment or an external framework checkout.

The loopback proxy switches to a new process once Shanraq reports a bound
listener. Old and new processes may overlap briefly. Keep background
workers and side effects out of development startup. Each successful
restart resets in-memory state. The last working process keeps serving API
requests if compilation or startup fails. Save again to retry. Press Ctrl+C
to stop the server and remove temporary builds.

The proxy reserves `/__shnrq/` for browser refresh and error assets. HTML
GET requests that accept text/html receive a local refresh script. The
browser shows development pages for build failures and HTTP 404, 405 or
500 with a request ID when available. For recognized compiler and template errors the page shows the source file and line. Raw errors stay in the terminal.
API paths under `/api/`, ordinary JSON clients and downloads keep their
original responses. A custom CSP that blocks same-origin scripts also
blocks automatic refresh. Normal binaries have no development proxy.

### Diagnostics and quality checks

`shnrq doctor` loads the HTTP settings, compares generated route wiring
with resource markers, compiles the application and runs its `-check`
mode. It never runs migrations or rewrites the wiring. For a mismatch,
review changes to resources and `routes_gen.go` before using `shnrq wire`.

`shnrq check` runs the same diagnostics, lists files requiring gofmt,
then runs `go vet ./...` and `go test ./...`. A failure exits nonzero.
Use `go test -race ./...` for an additional concurrency check.

### Deployment check

Use the same version of `shnrq` and the framework. Run it from any directory against a running instance.

```sh
shnrq ready https://app.example.com
shnrq ready -timeout 45s -successes 3 -host app.example.com \
  -release build-42 -json http://127.0.0.1:8090
```

Each round requests `/healthz` and then `/readyz` from the supplied origin.
Each probe must return HTTP 200, an application/json media type and the
Shanraq body `{"status":"ok"}` within 1 KiB. Whitespace is allowed.
Redirects fail the round. Each request has a two-second limit within
the overall deadline. Any failure resets the streak. By default the
command waits 500 ms between rounds and requires two consecutive passes
within 30 seconds.

Use `-host` for an HTTP virtual host. The URL still determines the network
destination and TLS certificate name. Use `-release` to require a matching
`X-Shanraq-Release` on both responses. See [building a labeled release](production.md#verify-a-release).

With `-json`, a valid invocation prints one report on standard output.
Use the exit code for automation. Zero indicates success. A timeout or
interruption exits nonzero and writes a diagnostic to standard error.
HTTP status zero means the last round had no response for that probe,
including when a failed health check skipped readiness.

```json
{"ready":true,"attempts":2,"consecutive":2,"health_status":200,"readiness_status":200}
```

### Blue-green rollout

Build the CLI from the current checkout. Keep both labeled instances
running. The final URL must reach the front end that routes visitor
requests. Use a trusted, absolute adapter path.

```sh
shnrq rollout -from v1 -to v2 -host app.example.com \
  -current http://127.0.0.1:8091 -candidate http://127.0.0.1:8092 \
  -switch /opt/shop/switch-route -smoke / -observe 30s -json \
  https://app.example.com
```

`-timeout` controls the candidate startup checks (default 30s).
`-observe` sets the post-switch observation window (default 30s).
`-smoke` adds an optional read-only GET path that must return 2xx.
The CLI connects directly to each origin and ignores proxy environment
variables during rollout. The Host override applies to every check.

Only `promoted` exits zero. With `-json` the report includes `outcome`,
`from`, `to`, the number of attempted post-switch checks (`checks`) and,
on failure, `failure` and any `recovery_failure`. Keep both releases running
on errors. See the [adapter contract and local rehearsal](production.md#blue-green-deployment).

### Canary rollout

Use `-canary` with a `canary-v1` adapter to move requests in four stages.
The following command uses the default thresholds.

```sh
shnrq rollout -canary -from v1 -to v2 -host app.example.com \
  -current http://127.0.0.1:8091 -candidate http://127.0.0.1:8092 \
  -switch /opt/shop/switch-route -smoke / -observe 30s \
  -min-requests 20 -max-errors 1 -max-p95 500ms -json \
  https://app.example.com
```

| Flag | Meaning |
| --- | --- |
| `-observe` | Time **per stage**. Four 30s stages take at least two minutes. |
| `-min-requests` | Minimum completed candidate requests in each stage, excluding probes. |
| `-max-errors` | Maximum percentage of candidate requests that failed, from 0 to 100. |
| `-max-p95` | Maximum 95th percentile latency, in millisecond resolution. |

The CLI checks 5%, 25%, 50% and 100% in order. At 5%, 20 completed
candidate requests typically require around 400 requests overall. Increase
the observation window for low traffic. Insufficient data triggers recovery.
The JSON report adds a `deployment_id` and a `stages` array with `percent`,
`requests`, `errors` and `p95_ms` for each stage entered. Values describe the
last sample. Zero counts may also mean a check failed before sampling.
See [canary deployment](production.md#canary-deployment) for operational limits.

### Adaptive rollout

Use `-adaptive` with a `canary-v2` adapter. It enables all four canary
stages and the existing absolute limits. With `-canary` alone the CLI
continues to use the fixed windows and `canary-v1` protocol.

```sh
shnrq rollout -adaptive -from v1 -to v2 -host app.example.com \
  -current http://127.0.0.1:8091 -candidate http://127.0.0.1:8092 \
  -switch /opt/shop/switch-route -smoke / -observe 30s \
  -max-p95-growth 25 -p95-slack 2ms -max-error-rise 0.5 -json \
  https://app.example.com
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `-max-p95-growth` | 25 | Allowed p95 increase as a percentage of the previous release's p95 |
| `-p95-slack` | 2ms | Minimum allowance for timing noise, in whole milliseconds. Use 0 for a strict percentage |
| `-max-error-rise` | 0.5 | Allowed increase in failure rate, in percentage points |

The larger latency allowance applies. With a baseline of 100 ms, the
candidate may take up to 125 ms. With a baseline of 1 ms, it may take
up to 3 ms. The absolute `-max-p95` and `-max-errors` limits still apply.

The JSON stage report adds `baseline` (previous release counts and p95),
`baseline_stage` (traffic weight when sampled), `window` (standard,
accelerated or extended) and `elapsed_ms`. A failure before sampling can
leave baseline fields absent. See [adaptive delivery](production.md#adaptive-delivery)
for timing, protocol details and rollback behavior.

### Supervise a release

Build the CLI from this checkout and use a trusted, labeled starter binary.
Run the command in the application's working directory.

```sh
RELEASE_ID=v1 make release OUT=bin/blue
shnrq supervise -host app.example.com -release v1 \
  -listen 127.0.0.1:8091 -replicas 2 "$PWD/bin/blue"
```

The first line on stdout is the loopback origin. Check it in a second terminal
with `shnrq ready -host app.example.com -release v1 http://127.0.0.1:8091`.
Child output and JSON lifecycle events go to stderr.
Both `supervise` and `failover` accept an optional `-cluster-file` before
the positional arguments. Use a different absolute path per process.
See [cluster reports](observability.md#cluster-reports) for examples.

| Flag | Default | Purpose |
| --- | --- | --- |
| `-host` | Required | Production host and probe Host header |
| `-release` | Required | Expected release on both probes |
| `-listen` | `127.0.0.1:8091` | Numeric loopback or private address, port 0 for automatic allocation |
| `-cert`, `-key`, `-ca` | None | Server chain, private key and gateway trust roots in PEM format. Required on private addresses |
| `-replicas` | 2 | Local process slots, 1 to 32 |
| `-interval` | 1s | Positive delay after each probe pair |
| `-max-restarts` | 5 | Replacements per slot, 0 disables replacements |
| `-backoff` | 1s | First retry delay, positive and at most 30s |

See [replica recovery](production.md#replica-recovery) for admission,
shutdown and recovery limits. Use a different port for each release.

### Failover across hosts

Build the CLI from this checkout. Start two supervisors for the same
release on separate machines as shown in [host failover](production.md#host-failover).
On each ingress host run a gateway behind the local reverse proxy.

```sh
shnrq failover -host app.example.com -release v1 \
  -listen 127.0.0.1:8090 -interval 1s \
  -cert gateway.pem -key gateway.key -ca nodes-ca.pem \
  https://node-a.internal:8443 https://node-b.internal:8443
```

Supply 2 to 32 distinct origins without paths, credentials, queries or
fragments. Use a numeric loopback listener (default `127.0.0.1:8090`).
The gateway prints its origin on stdout. It logs node transitions as JSON
on stderr. The default delay between checks is one second per node.
The Host and release are required. Use all three PEM flags for HTTPS.

For a local rehearsal, omit the certificate flags and use only HTTP on
numeric loopback addresses. Run these commands in separate terminals.

```sh
shnrq supervise -host app.example.com -release v1 -listen 127.0.0.1:8091 "$PWD/bin/blue"
shnrq supervise -host app.example.com -release v1 -listen 127.0.0.1:8092 "$PWD/bin/blue"
shnrq failover -host app.example.com -release v1 http://127.0.0.1:8091 http://127.0.0.1:8092
shnrq ready -host app.example.com -release v1 http://127.0.0.1:8090
```

Stop one supervisor and repeat the last check. Restart it at the same
address and watch for the `node ready` event before stopping its peer.

### Registered routes

`shnrq routes` runs the application's `-routes` mode without opening a
listener. It prints sorted patterns from calls to `Handle` and `HandleFunc`
on `shanraq.Mux`. A GET pattern also handles HEAD. A mounted handler is
listed at the mount point. Registrations made directly on its nested mux
are outside this list. The active environment determines which routes
are registered.

```sh
APP_ENV=production HTTP_ALLOWED_HOSTS=app.example.com shnrq routes
```

### Export OpenAPI

Run `shnrq openapi > openapi.json` in a new application or the framework
checkout. It executes the application's `-openapi` mode without listening.
The output includes resources registered through `api.Register` for the
active environment. Open `/api/docs` during development to try them.
See the [API guide](api.md) for contract tests and older projects.

### Earlier starters

Rebuild the CLI after upgrading the framework. The generator preserves
the older `*http.ServeMux` wiring style. For route inspection, compare
your startup code with a fresh `shnrq new` project. Use a shared
`*shanraq.Mux` for registration, update resource registration parameters
to `shanraq.Registrar`, and adopt the new wiring template and `-routes`
flag together. Preserve custom policies and handlers. Diagnostics require
the starter's `-check` flag. Live reload expects the JSON listening event
from `shanraq.Run` on stdout.

## Add a page

```sh
shnrq page about-us
```

Edit `views/pages/public/about-us.html` and save with `shnrq dev` running to serve
`GET /about-us`. Use lowercase letters, digits and single hyphens. Start with
a letter and keep the slug within 100 characters. The names `api`, `static`,
`healthz` and `readyz` are reserved. See [HTML pages](runtime.md#html-pages) for
pages that load request data.

## Generate a resource

```sh
shnrq resource products name:string price_tiyn:int64 active:bool
go test ./...
```

A **tiyn** is one hundredth of a Kazakhstani tenge (KZT). The example stores
prices as integers, so `{"price_tiyn":15000}` means 150.00 KZT. Use the minor
unit of your own currency when naming fields in other applications.

This creates a package in `internal/products/`, up and down migrations,
a seed file and registrations for `/api/products` and `/api/v1/products`
in new projects. Resource names `docs` and version segments such as `v1`
are reserved. The generator accepts
1 to 128 fields and reserves `id` for the server. It rejects the PostgreSQL
[system columns](https://www.postgresql.org/docs/16/ddl-system-columns.html)
`tableoid`, `xmin`, `cmin`, `xmax`, `cmax` and `ctid` before writing files.
Use lowercase names with underscores, up to 63 characters each.

Versioned POST and PUT operations require every writable field, including
explicit zero and false values. The original routes use the defaults below.

| Field type | SQL type | Original route validation |
| --- | --- | --- |
| `string` | `TEXT` | Requires non-blank UTF-8 text without NUL |
| `int64` | `BIGINT` | Defaults to zero when omitted |
| `bool` | `BOOLEAN` | Defaults to false when omitted |

The generated PostgreSQL store also offers `Page`, `GetMany` and `InsertBatch`.
See [PostgreSQL performance](postgres.md) for examples and limits.
Edit the generated package to add business rules. The generator refuses
to overwrite an existing resource. Add a new migration for schema changes.

## Generate a JSON encoder

Use matching CLI and framework versions starting with RC2. Follow
[Create an application](../README.md#create-an-application) for a local build.

New resources include `internal/<name>/json_gen.go`. Commit this file
alongside the model. A normal Go build compiles it without running the CLI.
To add the encoder to an older generated package or refresh it after a
supported model change, run these commands from the application root.

```sh
shnrq json products
go test ./...
```

The command reads `internal/products/resource.go` as Go source. Keep its
`// Shanraq resource` marker, the `Model` with an `int64` ID and embedded
`Input`, and the generated field naming convention. Each input field needs
a single plain JSON tag, for example `PriceTiyn int64` with `json:"price_tiyn"`.
The supported types are `string`, `int64` and `bool`. The command only
creates or updates the marked encoder file. Review validation, SQL,
migrations and the API contract separately after a schema change.

The compiler checks both struct declarations against the encoder, including
field order and tags. A mismatch fails the build. If you need a custom
shape, such as a field tagged `json:"-"` or `omitempty`, remove the generated
`json_gen.go` file to use the framework's regular encoding path. Rerun
your application tests and review the resulting API responses.
The generator refuses unsupported declarations and unmarked files.

## Generate a notification

```sh
shnrq notification report_ready
go test ./internal/notifications/report_ready
```

Choose a lowercase Go package name with optional underscores. The command
creates an editable package with a typed input, a rendering test and a pair
of embedded templates for each language (English, Kazakh and Russian). It refuses to replace
an existing directory. Publishing and [worker registration](notifications.md)
remain explicit. This command does not change HTTP routes.

## Rebuild route registrations

```sh
shnrq wire
```

Run this after adding or removing resource packages manually. It rewrites
`routes_gen.go` from packages with the `// Shanraq resource` marker.
Keep handwritten routes in `main.go`. The generated module also supports
`go generate ./...`.

## Export PostgreSQL scripts

```sh
shnrq migrate > migrate.sql
shnrq seed > seed.sql
```

Both commands write SQL to standard output. Review each script before
running it. Apply migrations first and use seeds only in development.
See [PostgreSQL](runtime.md#postgresql) for execution and checksum rules.
