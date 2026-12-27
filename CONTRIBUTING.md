# Contributing to Shanraq

You can help by trying one route, reproducing a benchmark, improving a
guide or sending a small fix. Use disposable data with the source build.

## Try JetHTTP

Run the [book API](docs/jethttp.md#run-the-book-api) on main. Check the found
and missing IDs. For native parser, routing or connection changes, run
`make check-jethttp fuzz-jethttp` and keep the [server guide](docs/jethttp.md) in sync.
Use the [CRUD reference](docs/benchmarks/jethttp-20261222/README.md)
for like-for-like measurements with the same backend and concurrency.

## Validate the checkout

Run `make check perf-ci`. Use PostgreSQL 16 tools on PATH as a non-root user.
CI runs `make test-postgres-batches` against a disposable cluster. This includes
the generated panel, role checks, session revocation and transactional imports.
Only the temporary application downloads pgx. For driver-free SQL checks
alone, run `make test-postgres`.
Run `make check-jethttp-crud check-jethttp-postgres` with Docker for both
CRUD backends. Smoke tests do not establish a throughput ranking.
The local journal under `benchmarks/history` and output under `bin` are private.
Use `make test-release` on a clean commit to exercise a native offline kit.

## Check an upgrade

Use a checkout with full tag history. Run `make check-compat` for public
API and starter checks or `make check-compat-postgres` to include a temporary
PostgreSQL cluster. See the [compatibility policy](docs/releases/compatibility.md)
for the baseline, test scope and how to handle a breaking change.

## Format HTML templates

Indent HTML and template blocks with two spaces per level. Put nested
sections, form controls and table cells on separate lines. Keep short
inline phrases together and preserve whitespace inside code samples,
`pre` and `textarea`. Check the rendered text around inline template calls.

Edit the source of generated markup. Run `go generate ./examples/reactive`
after changing the reactive views. For the CRUD tables, update
`scripts/perf/crud/snapshot.py` and regenerate `jet-tables.html` using the
[snapshot instructions](docs/benchmarks/jethttp-20261222/README.md).

## Update the public website

After editing public content, run `go generate ./cmd/site` and review
`cmd/site/history.json`. The generator hashes each anonymous production
page with analytics and waitlist enabled. Only changed HTML gets
a new UTC date. Commit the history with the page. CI checks the hashes.
The live store can change independently, so its sitemap entry omits a date.

Keep titles, descriptions, structured data and the visible text consistent.
Check `/sitemap.xml`, `/robots.txt`, `/llms.txt` and the social preview image
on the deployed host. The reader guide is optional plain text for tools
and people. Public pages must also work without JavaScript. Never include
operator reports, private URLs or customer records in discovery files.
