# shnrq CLI reference

Build the CLI in the Shanraq checkout. These commands add it to the current
shell's PATH.

```sh
go build -o bin/shnrq ./cmd/shnrq
export PATH="$PWD/bin:$PATH"
shnrq help
```

## Create an application

```sh
shnrq new ../shop example.com/shop
cd ../shop
```

The first argument is a new directory. The second is the application module
path. The generator copies the Go version from the framework and writes a
local `replace` directive for `shanraq.com`. When working outside the
checkout, pass `-local /path/to/shanraq.com` before the directory name.

Run `make release` in the generated directory to test and build
`bin/server`. See [production readiness](production.md) for configuration,
deployment files and `bin/server -check`.

Run all remaining commands from the application root.

## Add a page

```sh
shnrq page about-us
```

Edit `views/pages/public/about-us.html` and restart the app to serve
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
a seed file and registrations for `/api/products`. The generator accepts
1 to 128 fields and reserves `id` for the server. Use lowercase names
with underscores, up to 63 characters each.

| Field type | SQL type | Generated validation |
| --- | --- | --- |
| `string` | `TEXT` | Requires non-blank text |
| `int64` | `BIGINT` | Defaults to zero when omitted |
| `bool` | `BOOLEAN` | Defaults to false when omitted |

The generated PostgreSQL store also offers `Page` and `InsertBatch`.
See [PostgreSQL performance](postgres.md) for examples and limits.
Edit the generated package to add business rules. The generator refuses
to overwrite an existing resource. Add a new migration for schema changes.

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
