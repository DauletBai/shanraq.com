# Versioned resource APIs

For native HTTP/1.1 JSON endpoints, [JetHTTP resources](jethttp.md#routes-input-and-replies)
map collection and item methods to actions. The versioned HTTP handlers
and OpenAPI generator below use the standard Go handler interface.

Start with a [new application](../README.md#create-an-application). From its
root, generate a resource, export the contract and start the server.

```sh
shnrq resource products name:string price_tiyn:int64 active:bool
shnrq openapi > openapi.json
shnrq check
shnrq dev -addr 127.0.0.1:8081
```

Open [the explorer](http://127.0.0.1:8081/api/docs), choose **Create a
record**, edit the sample JSON and press **Send request**. Select **List
products** to read the result. The explorer sends real requests to this
application. The starter shares an in-memory store between the original
and versioned routes. A restart clears that store.

The current checkout generates a [typed response encoder](cli.md#generate-a-json-encoder)
for each new resource. Both APIs use it for single models, including
successful creates and updates. Collections keep their existing shape,
an array on the original routes and an object with `items` and `next_cursor`
on versioned routes. Input decoding, validation and OpenAPI stay unchanged.

The framework checkout has its own [tea demo](http://127.0.0.1:8080/api/docs)
when running `go run ./cmd/site` in development. Its editable collection is
independent of the read-only menu. A tiyn is one hundredth of a Kazakhstani
tenge (KZT). The example price of 15000 tiyn represents 150.00 KZT.

## Read and write

```sh
base=http://127.0.0.1:8081/api/v1/products
curl -i "$base" -H 'Content-Type: application/json' \
  -d '{"name":"Tea","price_tiyn":15000,"active":true}'
curl -G "$base" --data-urlencode 'filter[active]=true' -d 'sort=-price_tiyn&limit=10'
```

| Method | Path | Success |
| --- | --- | --- |
| GET | `/api/v1/products` | 200 with a page |
| POST | `/api/v1/products` | 201 with the created record |
| GET | `/api/v1/products/{id}` | 200 with a record |
| PUT | `/api/v1/products/{id}` | 200 with the full replacement |
| DELETE | `/api/v1/products/{id}` | 204 with an empty body |

IDs are positive signed 64-bit integers. POST and PUT accept a single JSON
object up to 1 MiB. Send all writable fields, including explicit zero or
false values. Missing or null fields fail validation. Generated string fields
require non-blank text without NUL. New starters return 422 with the
`invalid_text` field code for NUL before calling either store. The decoder
rejects unknown and duplicate keys.
Edit `Validate` in `internal/products/resource.go` to add business rules.

### Query a collection

```json
{"items":[{"id":1,"name":"Tea","price_tiyn":15000,"active":true}],"next_cursor":""}
```

- `filter[name]=Tea` matches exactly. Multiple field filters must all match.
  Use decimal integers and the literal values `true` or `false` for booleans.
- `sort=name` sorts ascending. `sort=-price_tiyn` sorts descending.
  The default is ascending ID. Ties use the ID in the same direction.
- `limit` defaults to 50 and accepts 1 through 100.
- Pass a nonempty `next_cursor` back as `cursor` with the same path,
  filters and sort. You may change the limit. Stop at an empty cursor.
  Unknown, repeated or malformed parameters on a list return 400.

The cursor contains the last sort value, ID and a fingerprint of the query.
It is encoded, readable and unsigned. Enforce authorization on every request.
Use short, public sort keys that fit in a URL. Concurrent changes to sort keys
can move records between pages. Each request reads the current data.

The development store filters and sorts a snapshot in memory. Generated
PostgreSQL stores use `Query.PostgreSQL()` to build a parameterized suffix
with registered columns and a limit of one extra row. Text uses the
`"C"` collation for byte ordering. Check query plans on representative data
and index frequent filter and sort combinations, including the ID tie-breaker.
For example, an index on `(active, price_tiyn, id)` can serve the query above.

## Errors

Versioned resource handlers use [RFC 9457 problem details](https://www.rfc-editor.org/rfc/rfc9457.html)
with `Content-Type: application/problem+json` and `Cache-Control: no-store`.
A missing field can produce the following response with HTTP 422.

```json
{
  "type": "about:blank",
  "title": "Unprocessable Entity",
  "status": 422,
  "code": "validation_failed",
  "fields": {"active": "required"},
  "request_id": "example"
}
```

Branch on `code` and optional field codes. The request monitor supplies the
optional `request_id`. Unexpected store errors are logged and return a generic
500. Outer middleware such as the host policy can reject a request before it
reaches these handlers. Original resource URLs keep their existing error
format, list array and numeric `after` parameter.

## OpenAPI and contract tests

The generator passes typed column accessors to `api.Register` in
`internal/products/api.go`. Registration creates five routes and their
[OpenAPI 3.1.1](https://spec.openapis.org/oas/v3.1.1.html) definitions.
The document covers explicitly registered versioned resources. Handwritten
HTTP handlers and original routes are outside its scope. Application-specific
validation rules remain in Go.

`shnrq openapi` builds and executes the application's `-openapi` mode using
the current environment. Keep startup logs off stdout when exporting JSON.
In development, `service.Docs()` snapshots the contract at startup and serves
`/openapi.json` and `/api/docs`. The explorer uses local assets.

Run `go test ./... -run TestAPIContract` for the generated tests or
`shnrq check` for the full project checks. The [apitest package](../api/apitest/)
checks input fixtures, documented status codes, media types, empty 204
responses, problem status and JSON shapes against the subset of schemas
Shanraq emits. To check compatibility across releases, also compare the
exported document with the last released contract. Tests built from the
current registration alone cannot detect every breaking change.

## Versions and existing applications

Create one `api.New(mux, "Shop API", "v1")` per major version. For a
breaking change, register the new input, model and accessors with a second
service using `"v2"`. Keep the original resource registration unique.
The generated `Mount` registers both URL families, so use `api.Register`
directly for the additional version. Call `Docs` once on the service you
want to explore. Each service can export its own document with `Export`.

Rebuilding the CLI preserves earlier wiring. To upgrade an older starter,
generate a separate sample with the same resource fields. Compare `main.go`,
the resource's `api.go`, memory constructor, PostgreSQL `Search` method and
contract tests. Merge these changes with your existing access policies and
validators. Once every resource implements `Mount`, replace the generated
`routes_gen.go` with the new starter's wiring and run `shnrq wire` and
`shnrq check`. Check `shnrq routes` in each environment.

In production, the starter omits the demo stores and explorer. Its export
has empty paths until you explicitly register resources. Connect a verified
PostgreSQL pool and apply authentication and authorization to both URL
families before enabling `registerPostgres(mux, db, service)`. Keep the
explorer local. See the [production guide](production.md).
