# shnrq CLI reference

Install the candidate from any directory with `go install shanraq.com/cmd/shnrq@v0.1.0-rc.1`.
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

Run all remaining commands from the application root.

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

Build both the CLI and the application against the current framework
checkout. The published `v0.1.0-rc.1` predates this feature. Follow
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
