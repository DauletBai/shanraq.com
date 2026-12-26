# Protected CRUD and Shanraq Admin

Use the RC6 CLI and module together. Add your Go binary directory to PATH.
Start in a directory where the library project does not already exist.

```sh
go install shanraq.com/cmd/shnrq@v0.1.0-rc.6
shnrq new library example.org/library --template api
cd library
shnrq resource books title:string 'state:enum(draft,live)' 'price:money?'
shnrq admin books
shnrq check
go run ./cmd/admin_books
```

## Preview a model

Open the loopback address printed in the terminal and paste one of the
temporary keys. The owner can create, read, fully replace and delete records.
The viewer can list and read them. Try signing out and switching keys in the
same process. The server checks permissions even if a client sends writes
directly. Keys are kept in page memory. Signing out clears the page. Stop the
process to invalidate both keys and discard the data.

Use test records only. Keys appear in terminal output. Keep the port local
and avoid shared logs or forwarding. The preview starts a separate JetHTTP
browser listener on a random port with its own memory store. It does not
contact the application's database, change its routes or add an OpenAPI path.

- Each page shows up to ten records. Request bodies are limited to 64 KiB.
- Empty optional fields become null. Enter money in minor units and decimal
  values as exact decimal text. Enter an array or JSONB value as JSON.
- Foreign keys are positive IDs. The memory store cannot enforce uniqueness
  or check related tables. Manage many-to-many links through the repository.
- `shnrq evolve` regenerates `cmd/admin_books/fields_gen.go` alongside the
  model. Keep custom preview rules in `cmd/admin_books/main.go`. Generating
  the same command twice refuses to overwrite it. Restart after regeneration.

## Run a PostgreSQL panel

In a new application, follow the first example through `shnrq resource books`.
Choose this mode **instead of** generating the temporary preview. Both
generators write to `cmd/admin_books` and refuse to overwrite it. The panel
edits the application's actual rows. Start with a disposable database.

```sh
shnrq admin books --postgres
go get github.com/jackc/pgx/v5/stdlib@v5.13.0
go build -o ./panel ./cmd/admin_books
shnrq migrate > review.sql
```

Inspect the SQL and apply it to the intended database with
`psql -X -v ON_ERROR_STOP=1 -f review.sql` using your migration credentials.
The driver belongs to the generated app. The framework module stays driver-free.

1. Set `ADMIN_DATABASE_URL` to a pgx connection string for that database.
   Supply `ADMIN_SECURITY_KEY` as 32 random bytes encoded in 64 hex characters.
   Generate it once, for example with `openssl rand -hex 32`. Keep it stable
   across restarts and panels sharing the database. Back it up separately
   from the database. Keep secrets out of source control and shell history.
2. Provision an owner with `./panel -bootstrap alice < /private/path/password`.
   Use a protected file or pipe from a secret manager, with at least 15
   characters. Interactive terminal input is rejected. The bootstrap command
   creates the separate `shanraq_admin` schema on first use and exits. Running
   it again with a new name adds an owner. Existing names cannot be reset
   this way. Reserve schema creation privileges for setup.
3. Switch to a runtime database role with only the required access to the
   model, referenced IDs, accounts, sessions, audit log and sequences.
   Set `ADMIN_CERT` and `ADMIN_KEY` to the PEM paths for a certificate trusted
   for localhost and its private key. Run `./panel` and open
   [the panel](https://localhost:18444/). It binds to IPv4 loopback. Keep
   it on a dedicated, trusted host. Cookies are shared across ports on a host.
4. Sign in, confirm the password, enter the setup key in an authenticator
   and submit its code. Store the recovery code privately and sign in again
   with a fresh code. Each new member must complete enrollment before accessing
   records. Sessions time out after 15 idle minutes. Public app accounts and
   cookies cannot grant panel access.

### Separate company workspaces

One generated command can serve the same model for up to 16 companies on
loopback. Give each company a dedicated PostgreSQL database with its own
credentials and security key. Databases may share a PostgreSQL cluster.
Apply the same reviewed model migrations separately to each database.

1. Set `ADMIN_TENANTS=alpha,beta`. Names start with a lowercase ASCII letter,
   followed by up to 30 lowercase letters or digits. Use no spaces.
2. Supply `ADMIN_ALPHA_DATABASE_URL`, `ADMIN_ALPHA_SECURITY_KEY`,
   `ADMIN_BETA_DATABASE_URL` and `ADMIN_BETA_SECURITY_KEY` via a secret manager.
   Use the same formats as in single-company mode. Restrict each database
   login to its own database. Budget up to eight open connections per company.
3. Use a trusted certificate covering both `alpha.localhost` and
   `beta.localhost`. Set `ADMIN_CERT` and `ADMIN_KEY` as above. Bootstrap each
   database separately, then switch to runtime credentials before serving.

```sh
./panel -tenant alpha -bootstrap alice < /private/alpha/password
./panel -tenant beta -bootstrap alice < /private/beta/password
./panel
```

Open `https://alpha.localhost:18444/` or `https://beta.localhost:18444/`.
Complete authenticator enrollment separately on each host. Each company has
its own accounts, sessions, roles, records and audit history. Bootstrap pins
the company name in `shanraq_admin.workspace`. Startup checks every binding
and stops on a mismatch. Named mode has no default host. Keep database routing
stable for the lifetime of each connection pool.

For an existing single-company installation, back up the database and merge
the updated generated command from a separate directory. Leave `ADMIN_TENANTS`
unset and run `./panel -upgrade` once with setup privileges before serving.
This adds metadata for single-company mode. It cannot rename a workspace
or split an existing database into multiple companies.

### Team and records

| Role | Permissions for this model |
| --- | --- |
| Viewer | Browse all rows, fields and referenced IDs |
| Editor | Viewer permissions plus create, replace and edit links |
| Owner | Editor permissions plus delete, import, export, manage the team and view activity |
| Custom | Viewer permissions plus a selected combination of editing, deletion, import, export and activity |

Only owners manage the team. In **Team**, create a reusable role and assign
it to members. Import and deletion require editing. To change a role's grants,
create a new role and reassign its members. Reassignment and disabling an
account revoke its sessions. Owners cannot be managed through the team screen.
Each account has one model-specific role. Use unique usernames across models
in the same database.

Search by substring, filter by the exact PostgreSQL text representation of
a field, or sort and page through ten rows at a time. Reference fields suggest
up to 20 IDs by prefix. On an existing record, **Related records** saves each
many-to-many field separately. Enter at most 100 distinct positive IDs.
Clear the field and confirm to remove all links. The interface supports
English, Kazakh and Russian. Model and field names come from the schema.

**Concurrent editing.** The panel sends the row version from the list with
updates and deletions. For links it also compares the original set of IDs.
If a version is missing or stale, the server returns HTTP 412. Copy your edits
before refreshing, then review the current values and reapply your changes.
The version uses PostgreSQL `xmin` for short editing sessions. Discard open
forms after a database restore. This token is unsuitable for permanent history.

**Import and export.** Export downloads the current filtered page as a JSON
array, without primary IDs or many-to-many links. Foreign key values remain
in the file. Check them against the destination database. Import creates
1–100 new rows and passes each through the generated service. An invalid row
rolls back the entire batch and its audit entries. Both directions are limited
to 64 KiB. Repeating a successful import can create duplicates.

**Activity** shows the current row count, panel creations (including imports),
updates and deletions over the last 24 hours, and the latest 50 changes to
records, links and access. Writes and audit entries commit together. The log
contains the actor, time, action and target. It omits row contents, password
changes and authenticator setup. There is no undo.

The panel is an internal tool for one model. Every member can read every row
in that model within the company. Keep the listener private. Add application
validation and review data access, link and write policies before using
sensitive data.

## Protect an application

The generated `books.Routes` remains an anonymous development example.
Register the service **instead of** that example on the protected listener.
For a generated library, save the following as `protected.go`. Pass the
application's existing token verifier and role lookup to the constructor.

```go
package main

import (
    "context"

    "example.org/library/internal/books"
    shnrq "shanraq.com"
    "shanraq.com/resource"
    "shanraq.com/resource/types"
    "shanraq.com/validation"
)

func protectedBooks(host string, db resource.Store[books.Model, books.Input],
    authenticate func(context.Context, string) (string, bool),
    role func(context.Context, string) string) (*shnrq.Server, error) {
    allow := resource.ByRole(role, map[string][]resource.Operation{
        "reader": {resource.List, resource.Get},
        "editor": {resource.List, resource.Get, resource.Create, resource.Replace},
    })
    service := books.Service(db, allow,
        validation.For("title", func(b books.Input) string { return b.Title },
            validation.MaxLength(120)),
        validation.For("price", func(b books.Input) *types.Money { return b.Price },
            validation.Optional(validation.Min(types.Money(0)))),
    )
    return shnrq.New(shnrq.Config{Host: host, Authenticate: authenticate},
        service.Routes("/api/books"))
}
```

JetHTTP resolves the bearer token to a subject. Only a trusted authenticator
should populate that value. Leave `AllowAnonymous` off. Keep public health
checks on a separate listener if they need anonymous access.

1. The service uses the registered operation and the authenticated subject.
   Empty subjects receive 401. Missing policies and unlisted roles receive 403.
   A custom `resource.Policy` can inspect the positive item ID. List and
   create use ID zero. HEAD uses the same read permission as GET.
2. The generated decoder checks the input shape and model constraints.
   Application rules run on valid creates and full replacements. A field
   keeps its first failure code. Validation errors return 422.
3. The service forwards the request context to the configured store. Storage
   errors retain the [JetHTTP CRUD mapping](jethttp.md).

An allowed list reads the store's collection. For multiple tenants, scope
the store's queries and writes to the tenant and enforce ownership in the
transaction. Item checks alone cannot filter a list. Direct repository calls
and relation helpers bypass the HTTP service. Protect them separately.

### Map account permissions to actions

With [account-backed API sessions](auth.md#account-backed-api-sessions),
pass this policy to the service to grant read access only.

```go
policy := resource.ByPermission(map[resource.Operation]string{
    resource.List: "books.read",
    resource.Get:  "books.read",
})
```

The policy checks the subject and effective grants from `ResolveBearer`.
It denies unmapped operations and requests without verified claims.
Scope the store to the caller's tenant before granting list access.

## Isolate tenant data

Use `resource.TenantServices` for a known set of customers. Build one protected
service per tenant. The example uses two independent in-memory stores. For
PostgreSQL, supply separate databases or repositories that restrict **every**
query and write to the correct tenant. The dispatcher does not rewrite SQL.

Save this as `tenants.go` in the generated library. Supply your own verified
identity lookup, membership directory and permission checks. Register these
routes once on the authenticated listener.

```go
package main

import (
    "context"
    "log/slog"

    "example.org/library/internal/books"
    shnrq "shanraq.com"
    "shanraq.com/resource"
)

func tenantBooks(
    resolve func(context.Context, string) (string, error),
    north, south resource.Policy,
) []shnrq.Endpoint {
    tenants := resource.TenantServices[books.Model, books.Input]{
        Resolve: resolve,
        Services: map[string]resource.Service[books.Model, books.Input]{
            "north": books.Service(books.NewMemory(), north),
            "south": books.Service(books.NewMemory(), south),
        },
        Audit: func(e resource.AuditEvent) {
            slog.Info("books", "request", e.RequestID, "tenant", e.Tenant,
                "operation", e.Operation, "target", e.TargetID, "status", e.Status)
        },
    }
    return tenants.Routes("/api/books")
}
```

The resolver receives the authenticated subject on each request, including
requests on the same TCP connection. Resolve membership on the server.
Never select a store from a client-supplied tenant name. Return an empty
string and nil error for a nonmember (403). An unknown tenant is also
denied. Return an error when the directory is unavailable (503). There is
no default store. Rebuild the routes to change the registry.

The optional audit callback runs synchronously after dispatch. It receives
the action status, request ID, subject, resolved tenant and target ID.
List and create have no target ID, so the event uses zero. A request
rejected before dispatch, such as an invalid bearer token, produces no
service event. Keep handlers concurrency safe and avoid recording secrets.
For a durable history of committed writes, record changes inside the same
database transaction. The callback alone cannot guarantee delivery.
