# Application guide

For a standalone JSON service see the [JetHTTP book API](jethttp.md#try-the-preview).
This guide covers the generated application and its standard HTTP handlers.

Start with the [sample application](../README.md#create-an-application).
Run [CLI commands](cli.md) from the generated module root. The HTML examples
work with the in-memory store. The database, token and worker examples
assume that the application supplies a PostgreSQL driver and a connected
`*sql.DB`.

## Versioned APIs

New resources include a [versioned API](api.md) with query parameters,
OpenAPI export and generated contract tests. Open `/api/docs` during
development to try a request against the running application.

## HTTP security

The starter applies `security.Policy` through [shanraq.Run](production.md) and serves the embedded
public tree through `security.Static`. Keep scripts and styles in local
files. See [HTTP security](security.md) for policies and deployment settings.

## Observability

The generated server assigns request IDs and exposes `/healthz` and `/readyz`.
Set `HTTP_ACCESS_LOG=1` to enable structured access logs. Follow the
[observability guide](observability.md) to check dependencies or serve metrics
on a protected listener.

## HTML pages

The generated project embeds its templates and CSS. Edit the source files and
use [shnrq dev](cli.md#development-commands) to refresh on save. There is no asset compiler.

```text
views/
  layouts/base.html
  partials/header.html
  partials/theme.html
  pages/home.html
  pages/public/about-us.html
public/app.css
public/theme.css
public/theme.js
```

The theme switch lives in `views/partials/theme.html`. Set shared colors in
`public/theme.css` and page-specific styles in `public/app.css`. The script
`public/theme.js` reads the saved choice before the first paint and falls
back to the operating system preference. Any button with the
`data-toggle-theme` attribute can switch themes.

Run `shnrq page about-us` to create the public page. The generated
application registers `GET /about-us` through `pages.PublicPages(mux)`.
This directory is specifically for public, data-free pages. Use lowercase
slugs with optional hyphens. Existing files are preserved.

For a page with request data, create `views/pages/products/show.html`.

```html
{{define "title"}}{{.Name}} · Shop{{end}}
<h1>{{.Name}}</h1>
<p>{{.Description}}</p>
```

Bind the loader in `application(ctx, cfg, mux, service)` after parsing templates.

```go
type ProductPage struct {
    Name, Description string
}
mux.Handle("GET /products/{name}", view.Handler(pages, "products/show",
    func(r *http.Request) (ProductPage, error) {
        return ProductPage{r.PathValue("name"), "Available in store"}, nil
    },
))
```

The page body fills the layout's `{{template "content" .}}`. Use
`{{block "title" .}}Default{{end}}` for a default title and
`{{template "partials/header" .}}` for an include. A separate clone per page
keeps overrides local. To register helpers, pass a `template.FuncMap` to
`view.Parse`. For another layout, parse a second set with its filename stem.
Use ordinary strings for untrusted data so html/template can escape them.
The public static directory is served at `/static/`. Keep secrets outside it.

## Validation

The generated `Validate` function returns one public error code per
invalid field. Both POST and PUT run it after JSON decoding and before
calling the store. For the products example, import
`shanraq.com/validation` in `internal/products/resource.go` and use the
following function.

`PriceTiyn` is the Go field for `price_tiyn`. A **tiyn** is one hundredth
of a Kazakhstani tenge (KZT). The example stores prices as integers, so
`{"price_tiyn":15000}` means 150.00 KZT. Use the minor unit of your own
currency when naming fields in other applications.

```go
func Validate(in Input) map[string]string {
    fields := map[string]string{}
    validation.Check(fields, "name", in.Name,
        validation.Required, validation.Text, validation.MaxLength(80))
    validation.Check(fields, "price_tiyn", in.PriceTiyn,
        validation.Min[int64](0))
    return fields
}
```

Start with an initialized map. Each check stops at the first failure for
its field. Checks on other fields still run. Any `func(T) string` works
as a rule. Return an empty string on success or a stable public code on
failure. Keep user data out of error codes.

| Rule | Error code | Behavior |
| --- | --- | --- |
| `Required` | `required` | Rejects empty or whitespace-only text |
| `Text` | `invalid_text` | Rejects invalid UTF-8 and NUL in [PostgreSQL text](https://www.postgresql.org/docs/16/datatype-character.html) |
| `Email` | `invalid_email` | Accepts a single bare email address |
| `MinLength(n)`, `MaxLength(n)` | `too_short`, `too_long` | Counts Unicode code points |
| `Min(n)`, `Max(n)` | `too_small`, `too_large` | Checks inclusive bounds on ordered types |
| `OneOf(values...)` | `invalid_choice` | Matches a value against a list of comparable values |

### Optional translations

On the original resource routes the default HTTP 422 response contains only `error` and `fields`.
To include messages, import `shanraq.com/kz` in the generated `main.go`
and replace the final `return mux` in `application(ctx, cfg, mux, service)` with this line.

```go
return shanraq.Chain(mux, shanraq.WithValidationMessages(kz.ValidationMessages))
```

For example, submit an empty name with `?lang=en`.

```json
{
  "error": "validation_failed",
  "fields": {"name": "required"},
  "messages": {"name": "This field is required."}
}
```

The translator uses `kz.Language` and supports `kk`, `ru` and `en`.
A supported query parameter takes priority over `Accept-Language`.
The fallback is Kazakh. Localized responses include `Content-Language`
and vary by `Accept-Language`. For HTML forms, call
`lang, messages := kz.ValidationMessages(r, fields)` directly.
Unknown codes receive a generic message. Pass a custom
`shanraq.ValidationTranslator` to support your own codes or languages.

## PostgreSQL

See [PostgreSQL performance](postgres.md) for pool budgets, metrics,
cursor pagination and atomic batch inserts.

The CLI writes scripts to standard output. It never connects to a database.
Create a disposable development database separately, then select it explicitly.
The following commands assume a local database named `shanraq_dev`.

```sh
shnrq migrate > migrate.sql
shnrq seed > seed.sql
# Inspect both files before executing them.
psql -X -v ON_ERROR_STOP=1 -d shanraq_dev -f migrate.sql
psql -X -v ON_ERROR_STOP=1 -d shanraq_dev -f seed.sql
```

Each script uses a single PostgreSQL DO block and a transaction-scoped advisory
lock. Files run in lexical order. The first migration installs the token and
job tables in the `shanraq` schema. The [cache migration](cache.md) adds
expiring entries with searchable tags. The [rate limit migration](ratelimit.md)
adds shared quotas. The sessions migration adds accounts and
browser sessions. Subsequent migrations add account security and private
[notifications](notifications.md). The ledger records each path and SHA-256
checksum. Applied files are skipped. Changing an applied file aborts the
batch. Keep applied files immutable and append new files for subsequent
changes. Only trusted, transaction-compatible SQL is supported. Avoid the
reserved delimiters `$shanraq$` and `$statement$`. Down scripts require
manual review and reconciliation with the ledger.

A host application with an existing `*sql.DB` can also use the same script.

```go
script, err := postgres.Script(os.DirFS("."), "migrations")
if err != nil {
    return err
}
_, err = db.ExecContext(ctx, script)
return err
```

To commit a business write and its job together, pass the same transaction
to the generated repository and the queue. This example uses the products
resource from the README.

```go
return postgres.Transaction(ctx, db, func(tx *sql.Tx) error {
    repo := products.Postgres{DB: tx}
    item, err := repo.Create(ctx, products.Input{Name: "Tea", PriceTiyn: 15000, Active: true})
    if err != nil {
        return err
    }
    _, err = queue.Enqueue(ctx, tx, queue.Job{
        Kind: "index_product",
        Payload: map[string]int64{"id": item.ID},
    })
    return err
})
```

## Access control

Use the [authentication guide](auth.md) to register browser login routes,
assign roles and direct permissions, and revoke sessions. Applications choose
the access policy and configure the encryption key and delivery method for
[authenticator enrollment and email recovery](auth.md#account-security).

For a custom password flow, store the result of `auth.HashPassword` and compare with
`auth.VerifyPassword`. The encoded format uses PBKDF2-HMAC-SHA256, a random
16-byte salt and 600,000 iterations. See the
[OWASP password storage guide](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html).

### Bearer tokens

Bearer tokens are independent of browser sessions. After authenticating a
user, assign permissions from server-side policy.

```go
tokens := auth.Tokens{DB: db}
token, err := tokens.Issue(ctx, auth.Principal{
    Subject: userID,
    Permissions: []string{"reports:create"},
    Expires: time.Now().Add(15 * time.Minute),
})
```

Return the token once over HTTPS. Clients send `Authorization: Bearer <token>`.
Avoid logging it. PostgreSQL stores only its digest, subject, grants and
expiration. Use `tokens.Revoke(ctx, token)` for logout or
`tokens.RevokeSubject(ctx, subject)` to revoke all tokens for a subject.
Revoke and reissue tokens when permissions change. Schedule removal of expired rows according
to the application's retention policy.

```go
mux.Handle("POST /reports", auth.Require(tokens.Lookup, "reports:create")(create))
```

Read the authenticated subject with `auth.Subject(r.Context())`. The middleware
requires every specified permission. Missing or expired credentials return 401,
insufficient permissions return 403, and storage failures return 500. Apply
record-level ownership rules in the application. Generated demo CRUD endpoints
are public until you add a policy.

## File storage

The [storage guide](storage.md) explains the file catalog migration,
session permissions, image processing and signed downloads. The
[accounts demo](../examples/accounts/) uses a temporary directory and
an in-memory catalog.

## Workers and schedules

See [notifications](notifications.md) for a complete example of rendering a
localized message, enqueueing it in a transaction and registering its handler.

[The reports example](../examples/reports/reports.go) connects a protected
endpoint, an hourly schedule and a queue worker. Supply the application pool
and a handler that accepts a context and a `queue.Delivery`. The payload is
JSON. The worker claims only the kinds listed in its `Handlers` map.
For example, a worker with only a `report` handler skips pending `mail`
jobs without consuming their attempts. You can run both workers against
the same table.

```go
worker := queue.Worker{
    DB: db,
    Handlers: map[string]queue.Handler{"report": generateReport},
}
return worker.Run(ctx, time.Second)
```

Configure at least one handler before calling `Run` or `Once`. Both reject
empty kind names and nil handlers. Keep the map unchanged while the worker
runs. Deploy a matching worker for every job kind your application enqueues.

- The queue uses PostgreSQL row locks with `SKIP LOCKED`. Job execution occurs
  outside the claim transaction. Run multiple workers for concurrency.
- Delivery is at least once. Make handlers idempotent. Acknowledge only after
  the side effect completes. The worker uses a one-minute lease by default
  and sets the handler deadline to 90% of it. Set a longer lease for longer
  work. Handlers must observe cancellation.
- Failures and panics trigger exponential retry delays capped at 1,024 seconds.
  The default limit is five attempts. Expired leases become claimable again.
  A matching worker marks an expired final attempt failed on its next poll. Stale attempts
  cannot complete a newer lease.
- Each schedule has a unique name and a fixed UTC interval. It enqueues the
  current slot immediately, then checks again at the configured resolution.
  Missed intervals are skipped. Scheduling keys are unique while the job rows
  remain in the database. Retain completed rows for at least the current slot.
- Monitor failed jobs and decide when to archive old rows. If the scheduler
  returns a database error, the host should handle it and restart as needed.
  Calendar expressions, lease renewal and automatic historical replay are
  outside this version.
