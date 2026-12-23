# Contributing to Shanraq

You can help by trying one route, reproducing a benchmark, improving a
guide or sending a small fix. Use disposable data with the release candidate.

## Try JetHTTP

Run the [book API](README.md#start-with-jethttp) on main. Check the found
and missing IDs. For native parser, routing or connection changes, run
`make check-jethttp` and keep the [server guide](docs/jethttp.md) in sync.
Use the [CRUD reference](docs/benchmarks/jethttp-20261222/README.md)
for like-for-like measurements with the same backend and concurrency.

## Validate the checkout

Run `make check perf-ci`. Run `make test-postgres` with PostgreSQL 16 tools
on PATH as a non-root user. The integration test creates a disposable cluster.
Run `make check-jethttp-crud check-jethttp-postgres` with Docker for both
CRUD backends. Smoke tests do not establish a throughput ranking.
The local journal under `benchmarks/history` and output under `bin` are private.
Use `make test-release` on a clean commit to exercise a native offline kit.

## Update the public website

After editing public content, run `go generate ./cmd/site` and review
`cmd/site/history.json`. The generator hashes each anonymous production
page with the standard kit and waitlist settings. Only changed HTML gets
a new UTC date. Commit the history with the page. CI checks the hashes.
The live store can change independently, so its sitemap entry omits a date.

Keep titles, descriptions, structured data and the visible text consistent.
Check `/sitemap.xml`, `/robots.txt`, `/llms.txt` and the social preview image
on the deployed host. The reader guide is optional plain text for tools
and people. Public pages must also work without JavaScript. Never include
operator reports, private URLs or customer records in discovery files.
