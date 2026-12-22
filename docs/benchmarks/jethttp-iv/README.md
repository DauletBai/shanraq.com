# JetHTTP IV · request timers and CRUD

Historical prototype. For the current public preview see the
[separate in-memory and PostgreSQL results](../jethttp-20261222/README.md).

22 December 2026 · Apple M2 · macOS on battery with Low Power Mode off at
preflight · Docker Linux arm64 · Go 1.27.5 · CGO disabled.

[Listener and examples](../../jethttp.md) · [Paired data](paired.csv) ·
[Ten servers](comparison.csv) · [Build dependencies](modules.txt) ·
[Scope microbenchmark](scope.txt)

## What changed?

The control runs the JetHTTP III eager deadline policy in the current
harness. IV opts into deferred timers for synchronous handlers. The
control build overlays only [the policy](../../../scripts/perf/crud/testdata/scopeIII.go.tmpl).
The same client executable drives both. The paired study answers a
different question from the subsequent ten-server comparison, which
uses the IV policy for every participant. Never splice rates between runs.

|Connections|III req/s|IV req/s|Change in medians|IV wins|
|---:|---:|---:|---:|---:|
|8|134,001|134,814|+0.61%|5/8|
|128|275,615|302,002|+9.57%|7/8|

Each rate is the median of the round scores. A score divides total
requests by total elapsed time across the five equal-count phases.
That is the harmonic mean of their rates. It describes sequential phases,
not simultaneous mixed traffic. The table compares independent medians.
The CLI report also gives the median of eight within-pair percentage
changes, a different statistic. The latter is +2.62% and +11.41% respectively.

### Paired measurements at 128 connections

|Method|III → IV B/req|III → IV allocs/req|III → IV CPU µs/req|III → IV p99 ms|III → IV p99.9 ms|
|---|---:|---:|---:|---:|---:|
|POST|536 → 344|12 → 9|7.09 → 6.45|1.715 → 1.507|4.409 → 4.663|
|GET|488 → 296|11 → 8|6.54 → 5.77|1.592 → 1.441|4.607 → 4.471|
|PUT|536 → 344|12 → 9|7.20 → 6.50|1.697 → 1.556|4.625 → 4.708|
|PATCH|512 → 320|13 → 10|7.17 → 6.42|1.537 → 1.347|3.862 → 4.066|
|DELETE|376 → 184|8 → 5|5.79 → 5.09|1.298 → 1.162|5.132 → 4.314|

At eight connections DELETE fell from 142,905 to 140,660 req/s, with
four wins in eight pairs. At 128 connections p99 improved for all
five methods but p99.9 was mixed. The largest window p99.9 readings
were 27.341 ms for III and 27.163 ms for IV. Roughly 66 observations
sit in the upper 0.1% of one window. All windows are included. These
short runs cannot establish a production latency objective.

The separate scope test includes no sockets. Polling saved 192 B/op
while a Done subscription added 80 B/op. The listener remains opt-in.
No changes to the public transport are implied.

## Ten-server comparison

[All methods, percentiles, memory and CPU](tables.md)

At 128 connections the IV listener reached 306,096 req/s, fasthttp
277,913 and Fiber 275,265. At eight connections the scores were
138,921, 135,004 and 133,711. Both sets use the median of four rounds.
The fastest and slowest rounds for the same adapter sometimes differed
by more than the gap between adapters. These are local observations.

## Workload and controls

* The server and client ran alone in their own containers on one host.
  Each had a 512 MiB limit. Server CPUs 0–1 and client CPUs 2–5 changed
  to server 4–5 and client 0–3 every two rounds. The harness verifies CPU
  sets in the containers. The host and its physical resources are shared.
* Each run alternates the order of 8 and 128 warm connections. The paired
  test runs each version first in four of eight rounds. The comparison
  rotates and reverses the order over four rounds. One outstanding request
  per socket. This closed-loop client does not model an independent arrival
  rate, a remote network, TLS, disk or a database.
* Each level warms up with 2,048 requests per method. Then 65,536 distinct
  items are created, read, replaced, patched and deleted in successive
  phases. A final untimed read requires a 404 for every item. The client
  checks status, exact body, request ID and response headers. Failed checks
  abort a run. There are 160 paired and 400 comparison windows.
* All adapters use the same Go action, sharded map, strict JSON v2 codec,
  four-second deadline, ID policy and response checks. The common handler
  uses Err and Deadline without waiting on Done. Goravel uses Gin without
  optional global middleware. Laravel Go uses the web kernel. Fiber and
  fasthttp use a connection-scoped parent. Bare fasthttp routes manually.
  Parameter conversions, body ownership, buffering and framework defaults
  differ. Only canonical requests shared by all servers were tested.
* Latencies are client-side nearest-rank percentiles per window. The
  tables give medians of window percentiles. CPU and heap counters are
  process deltas including sampling overhead. B/req measures allocations,
  not live memory. RSS is a process sample at the end of a phase. Every
  executable includes all adapters. No whole-framework or production
  performance ranking follows from these results.

## Reproduce from the repository root

Use Go 1.27.5, Python 3, Bash and local Docker with cgroup v2 and at
least six virtual CPUs. The first build needs module downloads. Adapter
dependencies live in a temporary module. No application credentials or
external server are needed.

```sh
make check-jethttp
make check-jethttp-crud
make perf-jethttp-context
make perf-jethttp-pair
make perf-jethttp-crud
```

Each Docker run writes a fresh directory below bin/perf. Use the printed
path for each run. Rebuild the archived tables without running Docker
with the following commands.

```sh
python3 -B scripts/perf/crud/snapshot.py | diff - cmd/site/templates/jet-tables.html
python3 -B scripts/perf/crud/report_test.py
```
