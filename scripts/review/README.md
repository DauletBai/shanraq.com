# Independent catalog review

Use a fresh checkout with Go 1.27.5+ and record the commit, local changes and
toolchain. This separate Go module pins the comparison adapters. It imports
the Shanraq checkout using a relative replace directive.

## Check the contract before measuring

Run from the repository root.

```sh
make review-catalog
bash scripts/review/smoke.sh
```

The first command verifies module checksums. It tests a three-item list,
each product and a missing product over TCP with exact JSON and status
checks. For each adapter it counts nonblank, noncomment lines starting at
the first function in its file after gofmt, including braces and router
configuration. Shared data, lookup, server startup, imports, tests, HTML
and database code are excluded. Compare the source as well as the counts.

The second command needs Grafana k6. It starts one server at a time on a
random loopback port and exercises both successful routes at 30 requests
per second for two seconds each. This is a functional check only.

## Two-machine protocol

Use two dedicated machines on an isolated network you control. Keep the
application on one machine and k6 on the other. Substitute the test server's
private IP below. Allow the load generator alone to reach the test port.
The demo server has no TLS or authorization.

On the application host, run one adapter at a time from the repository root.

```sh
cd scripts/review
go build -mod=readonly -trimpath -o /tmp/shanraq-catalog .
go version -m /tmp/shanraq-catalog
GOMAXPROCS=2 REVIEW_ADDR=10.0.0.10:8092 /tmp/shanraq-catalog shanraq
```

Use `gin`, `fiber` or `laravel` as the last argument for the other runs.
Shanraq uses the standard HTTP server with its typed handlers. Fiber uses
its own listener. Gin runs in release mode and Laravel Go uses its HTTP
kernel. Framework defaults differ, including response headers. This is a
comparison of small catalog applications. It does not measure the
Shanraq readhttp engine, SQL, checkout or the Rust financial engine.

On the load host, copy [catalog.js](catalog.js) from the same revision, then run
from its directory. Choose a new output directory for each trial.

```sh
export REVIEW_ORIGIN=http://10.0.0.10:8092
export REVIEW_ROUTE=/products/2
export REVIEW_RATE=100
out=$(mktemp -d)
k6 version
k6 run --no-usage-report -e REVIEW_SECONDS=10 catalog.js &&
  k6 run --no-usage-report -e REVIEW_SECONDS=60 catalog.js > "$out/summary.txt"
cat "$out/summary.txt"
```

Run `/products` separately. For each rate and route, alternate forward
and reverse adapter order over at least three pairs. Use the same warmup,
duration, CPU limits and client settings. Capture the actual rate, errors,
missed iterations, median, p95 and p99 for each round, plus CPU and peak RSS
on the server. Record client saturation and network limits. k6 validates every
body and fails the run on dropped starts, failed requests or mismatches.
Inspect failed trials and retain them alongside successful ones. Report
the full range and median per configuration. Fixed offered rates measure
latency at that rate. Do not infer peak throughput or rank tied results.
