# Contributing to Shanraq

You can help by trying one route, reproducing a benchmark, improving a
guide or sending a small fix. Use disposable data with the release candidate.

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
