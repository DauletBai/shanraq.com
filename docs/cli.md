# Shanraq CLI

Install with `go install shanraq.com/cmd/shnrq@v0.1.0-rc.9`. Add your Go binary
directory to PATH and verify the version with `shnrq version -json`.
A module installation pins that same release in new projects.

For offline development, run `go build -o bin/shnrq ./cmd/shnrq` in the
framework checkout, put its bin directory first on PATH and run `shnrq new`
from that checkout. Keep the source tree in place for local replacements.

## Compose a business application

Use the RC9 CLI and module together. From the framework checkout,
check the [sample sales desk](../examples/orders/blueprint.json) and create a new module.

```sh
go build -o bin/shnrq ./cmd/shnrq
bin/shnrq compose -check examples/orders/blueprint.json
bin/shnrq compose -local . examples/orders/blueprint.json ../sales-desk
cd ../sales-desk
go mod tidy
go test ./...
go build ./...
```

Use a UTF-8 JSON file up to 128 KiB. Version 1 accepts a project name
(start with a lowercase letter, then lowercase letters, digits or hyphens, 48 characters
total) and 1–12 models. Each model has a lowercase snake_case name and 1–128 fields.
Use the resource types below. Omit `id`. Reference a model by name with `ref(customers)`,
`one(customers)` or `many(tags)`. The generator orders migrations by dependency and
rejects cycles and unknown targets. Many-to-many links use a separate editor.

An optional `label` names a form control. The generated admin service enforces inclusive
`min` and `max` strings for int64, money in minor units and text length in Unicode code
points. Omit a limit to leave that end open. Null values on optional fields skip limits.
Keep large integers as canonical decimal strings.

Each model without a join table can define a workflow on a required enum. Specify the
initial state and a directed set of rules. Set `approval` explicitly on every rule.
Use `false` for a direct change, `true` for another owner, or `true` and ordered `reviews`
for named owners. Optionally pair `backup` with `backupMinutes` on a review.
The sample gives the manager 30 minutes, then the deputy 15 minutes before
other eligible owners can act. It requires a second review at 10,000 cents. Owner
names do not grant permissions. Bootstrap the accounts separately.

Read BUSINESS.md in the generated module before use. Review the SQL before applying it
to a fresh database. Build `./cmd/workspace` for a single private HTTPS application with
one PostgreSQL pool, sign-in and MFA enrollment. The sidebar opens each model. Follow
foreign keys in either direction from a saved record. Audit users can open Workspace
overview for counts and logged edits across models. Activity lists the latest 50 changes across the workspace with their section and actor.

In Team, new staff start with no sections. Owners choose Access beside a member to
set a department, a manager and an explicit list of sections, fields and record IDs.
Managers do not inherit access. A blank ID list allows all rows, including future
rows. An optional UTC deadline closes the section after at most 90 days. Clear
the section to revoke it sooner. Role permissions remain an upper bound. Full role
restores the original workspace-wide behavior. Restricted accounts cannot export,
import, view aggregate reports, look up related data, use approval actions or see
the audit log. Partial views are read-only. To upgrade an existing suite, back up
the database and run `./workspace -install-access` before starting the new build.
Existing accounts keep their role access until an owner restricts them.

### Multiple companies in a composed workspace

In RC9, `compose` can generate a suite for multiple named companies.
RC8 generates a single-company suite. Regenerate in a separate directory
and review changes before switching.

Set `ADMIN_TENANTS=alpha,beta` and follow **Separate companies** in the
generated BUSINESS.md. Use one database, restricted database login, security
key and MFA directory per company. The local HTTPS listener selects a company
by its configured hostname. The model selector only switches sections inside
that company. Owner creation and policy installation require an explicit
`-tenant` in named mode. Leave ADMIN_TENANTS unset for a single company.

For optional [corporate sign-in](openid.md), set `ADMIN_ALPHA_OIDC_FILE`
for Alpha or `ADMIN_OIDC_FILE` for a single company. Each workspace keeps
its own subject bindings, local authenticator checks and role assignments.
Choose a pinned key set or a trusted HTTPS `jwks_uri`. With `"directory": true`,
pipe trusted changes to `./workspace -tenant alpha -sync-directory` before
the first launch and on each change. See the [batch format and access
rules](openid.md#sync-staff-from-a-directory).

Owners can use **Team → End sessions** to require a staff member to sign in
again on every device in that company. Activity records the action. Use
**Disable** when the account must remain blocked.

Use a dedicated database. Changing the project name or model set requires an explicit
account migration. Standalone panel accounts do not acquire workspace roles. The starter
development API bypasses those policies and must stay isolated from business data.
The cloud plan lists a private service and secret names for operator review. Generation
does not apply SQL or provision infrastructure. Keep blueprint.json and regenerate in
a new directory to compare revisions.

## JetHTTP API starter

```sh
shnrq new ../library example.org/library --template api
cd ../library
shnrq resource books title:string pages:int64 active:bool
shnrq check
shnrq routes
go run .
```

Use the [action and browser profiles](architecture.md) to decide where to register routes. The default web starter also accepts `shnrq page about`. Run `shnrq doctor`
to inspect a project. Use `shnrq wire` after changing generated inputs.

## Generate a typed page

Save `<h1>{{.Title}}</h1>` in `views/native/book.html` and run
`shnrq html book` in the main package. Page names start with a lowercase
ASCII letter and contain only lowercase letters and digits (63 maximum).
The command checks the text-only grammar and writes `book_html_gen.go`.
Only files with the matching generator header can be replaced. Run the
command again after editing the template or any referenced layout or component.
Register a GET route explicitly. Try `go generate ./examples/reactive` from
the repository root to rebuild both the clock and the catalog. The catalog
uses `define`, `template`, `range` and `if` with an optional `else`.

See [Jet Templates](jethttp.md#jet-templates) (`shanraq.com/jettmpl`) for the page API, including `ReplyInto` and `LiveInto` for reusable buffers and optional browser updates.

## Generate a localized notification

Run `shnrq notification welcome` in a generated application, then run
`go test ./internal/notifications/welcome`. Edit the English, Kazakh and Russian
file pairs alongside `notification.go`. New packages call `mail.ParseNative`.
Review the [HTML grammar](template-engines.md#native-links-and-layouts)
before adding markup. Rendering a message does not send it.

## Generate a resource

`shnrq resource` generates the model and migrations. Both migration and seed commands print SQL to standard output. Keep seed data out of production. Review the SQL from
`shnrq migrate` and `shnrq seed` before applying it to a test database.
The demonstration server uses temporary data. See the
[API guide](jethttp.md#generate-a-native-api) for persistent storage.

The JetHTTP generator includes `GetMany`, `InsertBatch`, `UpdateMany`
and `DeleteMany` in the generated PostgreSQL repository. They are Go
methods only. See [batch limits and transaction semantics](postgres.md#update-or-delete-a-set).
Use matching CLI and module versions. Batch operations require `postgres.BatchIDs` from RC6.

## Typed resources and migrations

Choose an unused destination directory. Quote field arguments with shell metacharacters.

```sh
go install shanraq.com/cmd/shnrq@v0.1.0-rc.9
shnrq new library example.org/library --template api
cd library
shnrq resource authors name:string
shnrq resource tags name:string
shnrq resource profiles 'author_id:one(authors)' biography:string
shnrq resource books title:string 'author_id:ref(authors)' 'state:enum(draft,live)' 'labels:many(tags)'
shnrq evolve books title:string 'author_id:ref(authors)' 'state:enum(draft,live)' 'labels:many(tags)' 'price:money?' 'released:date?'
shnrq check
shnrq migrate > review.sql
```

Each resource keeps its generated BIGINT identity. Define referenced tables first.
The generated PostgreSQL repository accepts a pool or a transaction.
The in-memory example cannot enforce database constraints.

| Field type | JSON contract | PostgreSQL |
| --- | --- | --- |
| `uuid` | Hyphenated UUID string, normalized to lowercase | UUID |
| `date` | Calendar date such as `"2024-02-29"` | DATE |
| `datetime` | RFC3339 with zone, up to six fractional digits, normalized to UTC | TIMESTAMPTZ |
| `decimal` | Quoted decimal with up to 20 whole and 18 fractional digits, no exponent | NUMERIC with a range and scale check |
| `money` | Signed integer minor units, e.g. 1250 cents for USD 12.50. Define currency and scale in the application | BIGINT |
| `enum(draft,live)` | One of the declared lowercase labels | TEXT with a CHECK constraint |
| `jsonb` | JSON document, subject to PostgreSQL JSONB limits | JSONB |
| `string[]`, `int64[]`, `bool[]` | Flat arrays without null elements | TEXT[], BIGINT[], BOOLEAN[] |

Append `?` to a stored field for a nullable pointer. Missing and null values
both clear that column on PUT. Required fields reject missing and null values.
Use `types.NewArray` and `Values()` from `shanraq.com/resource/types` to copy
arrays. Direct Go writes should validate input before calling repository methods.

- `one(authors)` makes the foreign key unique. Each author has at most one profile.
- `ref(authors)` allows multiple books per author. Use `ListByAuthorId(ctx, id, after, limit)`.
- `labels:many(tags)` creates the junction table `books_labels`. Use `LinkLabels`,
  `UnlinkLabels` and `LabelsIDs` on the PostgreSQL repository. Removing either
  endpoint deletes its links. Authorize relation operations explicitly in your application.

Pass the entire desired field list to `shnrq evolve`. It compares with
`internal/<resource>/schema.json` and writes numbered up and down migrations
alongside the regenerated Go files. Keep the snapshot in version control.
The command does not inspect a live database. Review the SQL, then run
`psql -X -v ON_ERROR_STOP=1 -f review.sql` against the intended test database.
Repeat the same schema to generate no further changes.

Add a required column as nullable, backfill existing rows, then remove the
question mark in a subsequent migration. Update development seeds separately.
Edited generated code, removals, renames and changes to existing types or enum
labels require manual review. Older projects without a snapshot require a
reviewed baseline. Down scripts can discard data and never run automatically.

## Generate a local admin preview

In the application directory, run
`shnrq admin books` once, then `go run ./cmd/admin_books`. The terminal shows
a loopback address and temporary owner and viewer keys. This isolated preview
stores disposable data in memory. The application keeps its existing routes.
For a persistent panel, choose `shnrq admin books --postgres` instead, before
generating the command. Both modes use the same directory and preserve existing
files. Follow the [PostgreSQL setup](application.md#run-a-postgresql-panel)
for migrations, owner setup and HTTPS. To host the same model for several
companies, configure [separate workspaces](application.md#separate-company-workspaces)
with a database per company. To try model-driven reports in the RC9
checkout, build the [order desk example](../examples/orders/README.md).
For a disposable PostgreSQL panel, use `bash examples/orders/demo.sh` from
the checkout. For manual setup with your own database and certificate, run the [order approvals variant](../examples/orders/README.md#try-order-approvals)
in a separate directory. Its `--workflow` flag belongs to the example script.

Read [the service and admin guide](application.md) to add field validation,
bind role permissions and [isolate tenant data](application.md#isolate-tenant-data).

## Export OpenAPI

After generating the resources above, run the CLI in the
application root. Check the result before replacing an existing contract.

```sh
shnrq check
shnrq openapi > openapi.preview.json
```

The output is an OpenAPI 3.1 JSON document with collection and item paths,
separate input and response schemas, list pagination and the error envelope.
A stale route file, missing snapshot or edited model can prevent export.
Review changes before regenerating. The command describes generated development
CRUD only. Add custom routes, access requirements and deployment details separately.
[Repository filters and loaders](postgres.md#typed-queries-and-relations)
are Go methods and do not add HTTP endpoints.

## Development explorer

Run `make run` and visit [the tea explorer](http://127.0.0.1:8080/api/docs).
The demo has a disposable in-memory collection. Export the contract with
`go run ./cmd/site -openapi`. The production site omits the demo and its specification.
