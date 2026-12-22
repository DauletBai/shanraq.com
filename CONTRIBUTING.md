# Contributing to Shanraq

You can help by trying one route, reproducing a benchmark, improving a
guide or sending a small fix. Use disposable data with the release candidate.

## Try JetHTTP

Run the [book API](README.md#start-with-jethttp) on main. Check the found
and missing IDs. For native parser, routing or connection changes, run
`make check-jethttp` and keep the [server guide](docs/jethttp.md) in sync.
Use the [CRUD reference](docs/benchmarks/jethttp-20261222/README.md)
for like-for-like measurements with the same backend and concurrency.

## Try one route

From a checkout with the Go version in [go.mod](go.mod), run the
[executable examples](example_test.go).

```sh
go test -v -count=1 -run '^Example(JSON|Decode)$' .
```

The first example serves an item using a standard Go router. Try changing
the path and expected ID together. The second checks both an accepted
order and a request with an unknown field. Neither opens a port or needs
a database.

[Share first run feedback](https://github.com/DauletBai/shanraq.com/issues/new?template=first-run.md)
or [search existing issues](https://github.com/DauletBai/shanraq.com/issues).
A short reproduction is particularly useful. Keep credentials, customer
information, raw profiles and sensitive security findings out of public
issues and pull requests.

## Send a change

1. For a change to public behavior, describe the use case and compatibility
   impact in an issue first. For a small fix, a focused pull request is enough.
2. Keep the framework and CLI standard-library only. Use English for code
   comments, examples and documentation.
3. Add a test that exercises the change, update the relevant guide and
   format changed Go files with `gofmt`.
4. Run `make check` with the race detector available. List the checks you
   ran and any checks you could not run. For HTTP transport changes, also
   run `make perf-network` with Bash and OpenSSL 3.

For performance work, use the [measurement guide](docs/performance.md).
Report the same workload before and after. Include cold starts, warm
windows, tail latency and errors or missed starts. Indicate whether
the client, application or both changed.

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
