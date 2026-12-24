# Shanraq CLI

Install with `go install shanraq.com/cmd/shnrq@v0.1.0-rc.5`. Add your Go binary
directory to PATH and verify the version with `shnrq version -json`.
A module installation pins that same release in new projects.

For offline development, run `go build -o bin/shnrq ./cmd/shnrq` in the
framework checkout, put its bin directory first on PATH and run `shnrq new`
from that checkout. Keep the source tree in place for local replacements.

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

The local JetHTTP generator includes `GetMany`, `InsertBatch`, `UpdateMany`
and `DeleteMany` in the generated PostgreSQL repository. They are Go
methods only. See [batch limits and transaction semantics](postgres.md#update-or-delete-a-set).
Use a matching CLI and module checkout. These methods require the new
`postgres.BatchIDs` helper and are unavailable in RC5.

## Development explorer

Run `make run` and visit [the tea explorer](http://127.0.0.1:8080/api/docs).
The demo has a disposable in-memory collection. Export the contract with
`go run ./cmd/site -openapi`. The production site omits the demo and its specification.
