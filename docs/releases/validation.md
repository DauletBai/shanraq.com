# Local release validation

Use a clean checkout with the RC tags, the Go version from go.mod, Python 3,
PostgreSQL 16 tools on PATH and a local Docker daemon with the postgres:16
image available. Run as a regular user. Cache the API checker modules and
pgx v5.13.0 first if running offline. Allow a few minutes per command.
Run the checks one at a time on an idle development host. The security
check needs network access to the Go vulnerability database and access
to the pinned scanner modules through the Go proxy or a local cache.

```sh
make check-release-local
make check-jethttp-soak
```

Neither command pushes commits, tags a release or connects to an application
database. Run the first command on each supported host before distributing
its native kit. It exercises the race suite, dependency and allocation
checks, bounded parser fuzzing, [upgrade tests](compatibility.md), temporary
PostgreSQL databases and the native kit built from HEAD. It also runs the
dependency audit, rehearses tag selection against a local Git remote and
checks the site configuration in production mode.

Run `make check-module-install` separately to repeat the packaging check.
It builds a module archive from HEAD, uses a temporary file proxy and an
empty module cache, installs the version in `cmd/site/discovery.go` and
checks two generated applications offline. Confirm public distribution
separately after tagging as described in [release automation](automation.md).

The Docker probes stop, pause and crash their own disposable PostgreSQL
instances. The health route must
stay available during the outage, database requests must report 503, and
100 consecutive database requests must succeed after recovery.

## Security and release freeze

Run `make check-security` to repeat the security check by itself. It uses
[govulncheck](https://go.dev/doc/security/vuln/) v1.11.0 in a temporary
directory. It verifies downloaded modules and scans each Go module with
tests included. The shop server also runs under the race detector.
Record the database timestamp, scanner version and Go version. Review any
findings before retrying. A failed download or scan fails the check.
The scanner reports known issues for the active build configuration.
It cannot establish the security of the deployed application or its proxy.

For a local freeze, run `make check-release-local` from a clean checkout
with the intended toolchain. It clears any previous receipt before testing.
It writes `bin/audit/release-freeze.txt` only after the checks pass with
the same clean commit, tree, advertised version and Go toolchain at both
ends. Keep this file local. Run `make check-freeze` before handoff. Set
`RELEASE_VERSION` to check an expected version as well. Changed files,
a new commit or a toolchain change require a fresh rehearsal. A receipt
is local evidence only. Hosted CI tests the actual revision independently.
For a release candidate limit edits to reviewed fixes, tests and release
documentation. Repeat validation after each change.

## Check statement coverage

Run both checks on the same checkout. Each command writes a separate Go
coverage profile under `bin/audit/`. A failed command blocks the release.
Use only the reports from the current run.

| Package | `make audit` | `make test-postgres-batches` |
| --- | ---: | ---: |
| `auth` | 80% | 90% |
| `resource/admin` | 25% | 85% |
| `resource/types` | 100% | 100% |

The first column measures the repository tests in `coverage.out`. The second
combines tests of these three packages with the generated products panel,
sales workspace, order workflow and books model running against temporary
PostgreSQL databases. The generated modules supply the database driver.
Their own source files do not count toward library coverage.

The integration check starts with a fresh library profile. It checks block
positions and statement counts for every package in each fixture's scope,
counts a block once if any test ran it, and applies the minimums before
rounding. Inspect missed statements with
`go tool cover -func=bin/audit/postgres.out`. A coverage percentage measures
execution only. Review the assertions for role and session changes, isolation,
rollback and recovery when changing these contracts.

## Saturate a local listener

The second command is opt-in on macOS and Linux. It needs 2,048 available
file descriptors. Leave GOMAXPROCS unset to use the runtime CPU budget.
The test opens a loopback listener on an ephemeral port. Client and server
share one process. Expect high CPU use. On macOS a critical pressure sample
stops the test. On Linux check available memory and container limits first.

- Run 8 and 128 active connections for five seconds each, then three
  40-second waves at the default 512-connection limit. Finish with another
  five seconds at 8 connections. Every connection must complete work.
  Each client checks its own JSON value, status and declared length.
- Close the peers between waves. Allow five seconds for goroutines to
  drain. Collect twice before sampling the live heap. Fail above the
  initial goroutine count or over 8 MiB above the first full wave's
  idle heap. This catches large retention changes. Inspect smaller growth
  over longer tests before ruling out a leak.
- On a fresh listener occupy 128 action slots and send 384 more requests.
  Require a busy response with status 503 and EOF for each excess request.
  Release the handlers and reuse all 128 original connections successfully.

Inspect `bin/perf/jet-soak.*/run.log`, `resources.log`, `build.txt` and
`exit-status`. The local journal in `benchmarks/history/soak.csv` keeps
completed windows with the run status. Only use runs with status zero.
Reported percentiles are histogram bounds in 50 µs bins with a final
overflow bin. RSS includes driver buffers and the Go runtime. Live heap
is measured after drain. Neither measures server-only memory. Treat the
loopback rate as a saturation diagnostic for this host.

## Extended stability checks

Run these separately from performance comparisons and from each other.
They are opt-in and do not change the default server configuration.

```sh
JETHTTP_MINUTES=10 make check-jethttp-endurance
make test-jethttp-faults
```

The first command defaults to 60 minutes. Choose 1–1440 whole minutes.
It uses the same loopback and host monitor as the short saturation check.
The same 480 TCP connections stay open through 30-second measurement
windows. Clients synchronize between windows. A separate client attempts
an abortive close every 100 ms, alternating between incomplete and complete
requests. It must open a new connection and verify a fresh reply after
each close. This checks availability, not whether the server processed
every abandoned request. Reconnects do not contribute to the GET rate.

Compare the first and last windows, the worst latency, and the two
five-second controls at eight connections. Active heap samples include
uncollected allocations. Compare the idle samples after collection for
retention. Inspect `bin/perf/jet-endurance.*/` for raw logs and controls.
The private `benchmarks/history/endurance.csv` records the sustained
windows only. A nonzero exit status invalidates the entire run.

The second command uses the local Docker daemon and an isolated, disposable
PostgreSQL 16 container. It stops and restarts the database, freezes and
resumes it, then kills the database process and restarts the container.
JetHTTP and its pool stay up. A 200 ms query deadline lets the action return
503 before its 500 ms request deadline. Health requests run independently.
Every cycle requires the following outcomes.

- At least ten successful reads before interruption and ten controlled
  refusals during the outage, then 100 successful reads in a row.
- Successful health checks throughout, including during each outage.
- All markers committed before each interruption remain readable in order.
  The probe never retries writes with uncertain outcomes.

In `benchmarks/history/faults.csv`, `outage_ms` measures the time from
the first observed 503 to the first subsequent successful read, including
the intentional downtime and orchestration delays. It is not a database
restart time or a production recovery objective. Container samples are in
`bin/perf/jet-faults.*/resources.log`. These tests do not exercise replica
promotion, cross-host network partitions or a production TLS proxy.

## Compare a candidate with RC8

Set JETHTTP_BASELINE_DIR to the absolute path of a separate clean RC8
checkout. The Docker comparison needs eight vCPUs. Run these separately.

```sh
JETHTTP_FOCUS=1 bash scripts/perf/crud/run.sh --cross
JETHTTP_FOCUS=1 bash scripts/perf/crud/run.sh --postgres64
```

In each run check the exit status, individual rounds, p99 and p99.9,
CPU time, client utilization, memory pressure and SQL audit where applicable.
Compare the same storage, concurrency and pool configuration. A median of
paired changes can differ from the change between two medians. Keep the raw
runs local. A successful local run still needs independent CI and staging
checks with the intended TLS proxy, endpoints and deployment limits.
