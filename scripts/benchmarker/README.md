# Shanraq candidate for Web Frameworks Benchmark

Targets the [v2 scenarios](https://github.com/the-benchmarker/web-frameworks/blob/bb5c6a7daec64c03004d654fa70ae5b4b2b20caf/SCENARIO.md).
The app uses Shanraq's Mux, typed JSON handlers and NewServer with the Go
standard HTTP transport. The benchmark driver connects from another container.
Keep readhttp restricted to trusted loopback connections. This application
has no authentication or TLS and belongs only on an isolated benchmark network.

Run `go test ./scripts/benchmarker` from the Shanraq checkout. To test
the published dependency independently, use a fresh working directory in
a checkout of the upstream develop branch. From the Shanraq repository:

```sh
dest="${BENCHMARKER_ROOT:?Set the upstream checkout path}/go/shanraq"
mkdir "$dest" &&
cp scripts/benchmarker/{config.yaml,main.go} "$dest/" &&
cp scripts/benchmarker/go.mod.tmpl "$dest/go.mod"
```

For local testing, also copy main_test.go. From the new directory use
Go 1.27.5 or later with GOWORK=off, run `go mod download shanraq.com`,
`go mod verify` and `go test -mod=readonly .`. Keep the local test file
out of the submission. The three implementation files are config.yaml,
main.go and go.mod. Confirm the current upstream layout before opening a PR.

Follow the [contribution guide](https://github.com/the-benchmarker/web-frameworks/blob/develop/CONTRIBUTING.md)
from the benchmark root. Generate the manifests and run the container checks
before requesting review.

```sh
bundle install
bundle exec rake config
make -f go/shanraq/.Makefile build
make -f go/shanraq/.Makefile test
make -f go/shanraq/.Makefile unbuild
```

Disclose the maintainer relationship, tag and transport. Only compare results
from the same scenario revision, container environment, load and hardware.
