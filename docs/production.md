# Deployment checklist

The site runs the JetHTTP web profile. Build its binary and embedded
templates, examples and assets from the same checkout used for local testing.
The generated application uses the action profile. Check its host and
request limits separately. For a [WebSocket feed](websocket.md), configure
a separate upstream for the upgrade route.

```sh
go build -o bin/site ./cmd/site
APP_ENV=production HTTP_ALLOWED_HOSTS=shanraq.com ./bin/site -check
```

Use a private listener behind a TLS proxy. Set `HTTP_ADDR` and list the
exact upstream authorities in `HTTP_ALLOWED_HOSTS`. Check the
[profile limits](jethttp.md#proxy-contract). For browser requests the proxy
must send HTTP/1.1 with a single Host, no duplicate headers and a known
length for request bodies. Review origin handling for writes.

Verify `/healthz`, `/readyz`, static assets, sitemap, module discovery,
store, forms, metrics access and shutdown on staging. Check current proxy
rules and keep the previous binary and configuration available for rollback.
Test [browser sessions](auth.md#browser-sessions) over HTTPS with your proxy.
Test [WebSocket feeds](websocket.md) on a dedicated private listener behind
a TLS proxy. The sample feed serves synthetic data only. Review per-tenant
authorization, proxy timeouts and delivery semantics before rollout.
The S3 backend and CLI rollout commands are outside this build.

## Rehearse failure and recovery

The shared TCP listener retries selected
temporary accept errors, including descriptor exhaustion. The delay doubles
from 5 ms up to 1 s and resets on a successful accept. Existing requests
can finish during a retry. Shutdown interrupts the wait. Other accept errors
still close the server and return the error to the caller. Monitor file
descriptor usage separately. A persistent shortage can prevent admission
even while the process is running.

Set `MaxConnections` below the process descriptor limit with room for the
database pool, files and other listeners. On the action profile, use
`MaxInFlight` to cap simultaneous handlers. Pass the request context to
database calls. An action must observe cancellation itself.

For a long-lived listener, interrupted clients and repeated PostgreSQL
outages, run the [extended stability checks](releases/validation.md#extended-stability-checks).

Run `make test-jethttp-recovery` with local Docker and the `postgres:16`
image already present. The test builds a disposable module with pgx,
creates an isolated database, stops it and starts it again. One JetHTTP
process serves a health route and a read-only database route. The sample
action maps database failures to 503. The test requires continued health
responses, 100 consecutive successful reads after recovery and no
outstanding pool or gate reservations after shutdown. It does not replay
writes or test transaction durability.

Run `make test-jethttp-overload` to compare a fixed limit of 16 with
[adaptive admission](jethttp.md#adaptive-overload-protection) from 2 to 16.
The local Docker probe alternates policy order over four pairs per profile.
It simulates a 6 ms dependency in memory or queries PostgreSQL 16 using
`pg_sleep(0.006)`. Both profiles start with 16 slots. The probe sends
1,000 requests/s for 2 s, holds 12 slots for another tenant while sending
1,200/s for 4 s, then releases them and sends 1,000/s for 3 s.

Successful work requests reuse TCP connections. A 503 closes the socket.
Health probes open separate connections and bypass the dependency limiter.
Check success counts, refusals, responses within 12 ms and dispatch lag
together. Latencies include dispatch delay and connection setup for successful
work only. Recovery starts when the competing client releases its slots.
The report counts refusals among arrivals scheduled in the first 250 ms
and gives the scheduled end of the first 100 consecutive successes in
arrival order. This milestone does not rule out later refusals.

Compare the local 503 counts at maximum and reduced capacity in each
phase. Check dispatch lag before attributing short spikes to the server.
The default policy rejects immediately at the ceiling. When sizing it, check
total downstream capacity across replicas before raising it.

Run `make test-jethttp-wait` to repeat the three phases with two adaptive
policies. Only the wait variant allows four pending requests for up to
3 ms at the ceiling. Run `make test-jethttp-spikes` for a separate
two-second test at the same average 1,000 arrivals/s. In each 20 ms
period, 16 requests are scheduled together and four more 5 ms later.
These clustered arrivals test whether a short wait can absorb a spike
without raising the concurrency ceiling. Check the number admitted after
waiting alongside refusals and successful responses within 12 ms.

Three local tests compare immediate refusal, bounded FIFO and experimental
predictive FIFO. All use an adaptive limit of 2–16 and a 10 ms action
target. Both queues allow up to four pending requests for at most 3 ms.

* `make test-jethttp-predict` runs all six policy orders per profile.
  Each run repeats the two-second clustered workload with the dependency
  delay raised from 6 to 8 ms, retaining limiter history between phases.
* `make test-jethttp-predict-load` rotates policy order over three rounds
  per profile using the normal, competing-tenant and recovery phases above.
  Compare total successes, refusals, dispatch lag and successes within
  12 ms together. Successful p99 alone can improve by refusing more work.
* `make test-jethttp-predict-crud` rotates policy order over three rounds
  per profile. Each uses the eight-client CRUD cycle below for eight
  seconds with no artificial delay. The generator samples each method
  every sixteenth cycle per worker, including both GETs. These client
  timings include network and server work. Compare policies within this
  run, separately from the twenty-second control.

PostgreSQL pool counters are differences between phase boundaries.
They exclude competing reservations and CRUD warm-up. Each successful
operation must acquire exactly one connection. Mean acquisition time
covers all acquisitions. Mean wait when empty covers only acquisitions
that found the pool empty. Neither metric measures SQL execution alone.

To measure admission overhead separately, run
`go test -run '^$' -bench '^BenchmarkAdaptiveAdmission$' -benchmem -cpu 1,2 ./jethttp`.
The same empty action runs alone, under a fixed ceiling and under all three
adaptive policies. The benchmark checks accepted counts and excludes network, storage
and parsing costs.

Run `make test-jethttp-sustained` to exercise actual CRUD in memory and
with PostgreSQL 16 under fixed and adaptive admission without waiting. Two pairs per
profile alternate the order. Eight persistent clients each warm up with
one cycle, then run for 20 seconds and finish the current cycle.
Each cycle creates a record, reads it back, replaces it, checks the new
value with a second read and deletes it. The client waits for each reply.
Throughput counts all five requests. Tail latencies measure whole cycles.
Any refusal, unexpected response, leftover row or leaked slot fails the run.
This checks steady operation below the initial limit. It does not measure
recovery under contention or establish a cross-framework ranking.

The load tests require six Docker virtual CPUs. A private Docker network
connects JetHTTP (CPUs 0–1), the generator (2–3) and PostgreSQL (4–5).
The API and generator each have a two-CPU quota and 192 MiB of memory.
PostgreSQL has a one-CPU quota and 384 MiB. They still share one host.
Check `resources.log`, the recorded CPU sets in `build.txt` and the fixed
control for host noise. Only use complete runs with exit status zero.
Keep local results under `bin/perf/jet-overload.*` and
`bin/perf/jet-sustained.*` separate from older loopback runs and from
the published CRUD comparison.

## Database trials

Run these Docker targets separately. The server, load generator and
PostgreSQL 16 use separate virtual CPU sets on one host. All tests
require fsync, synchronous commits and full-page writes. Four rounds
rotate 8, 32, 64 and 128 persistent clients. Each PostgreSQL pair runs
in ABBA order over those rounds. All 16 sessions are warm. Admission is
fixed at 128 and any refusal or unfinished request invalidates the run.

* `make test-jethttp-db-grid` compares pgx automatic statement caching
  and explicit named preparation with identical SQL. A separate memory
  control exercises JetHTTP without SQL. Five seconds per trial, five
  requests per cycle (create, read, replace, read, delete). Method p99
  uses every sixteenth cycle per worker. Both reads are checked.
* `make test-jethttp-db-batch` compares 24 single-row commands with
  three set-based commands inside the same explicit transaction per POST.
  Each job inserts eight distinct rows, increments them and removes them
  with a predicate on the updated value. Both paths check counts, rollback
  on a forced constraint violation before timing and leave the table empty.
  Four seconds per trial. This measures a synthetic SQL pattern with
  pgx and the framework's parameter helpers. Generated repositories use
  database/sql and are tested separately.
* `make test-jethttp-db-schedule` keeps the three set-based commands and
  explicit transaction identical in both arms. Compare direct pgx pool
  acquisition against `postgres.Gate.Do` around the whole transaction
  with eight slots and room for 128 waiters. The 500 ms request deadline
  precedes the one-second queue limit. Both arms instrument time before
  the transaction helper. Admission and acquisition times are means per
  job. Combined time adds both means and excludes SQL execution.
  Use end-to-end p99 and completed jobs/s to judge the policy.

Reports use elapsed time through worker completion, median round rates,
median round percentiles and the median of within-round relative changes.
A cycle percentile covers all requests in that cycle. Compare like units
within the same scenario. Inspect raw rounds, pool waits and resource logs
before drawing conclusions from short trials. The local CSV journals record
the observed power source and peak sampled macOS memory pressure. Keep
runs marked `mixed` separate. Missing samples are not proof of stable power.
Results stay local.


## Compare the engine against a release

Set `JETHTTP_BASELINE_DIR` to an independent, compatible framework source
tree and `JETHTTP_FOCUS=1` for the following two local runs.

```sh
bash scripts/perf/crud/run.sh --cross
bash scripts/perf/crud/run.sh --postgres64
```

Each run rotates the baseline, working tree, Fiber and fasthttp through
four rounds. Both JetHTTP builds use the same harness and dependencies,
with BatchReads disabled. Use a clean baseline and record its revision.
The client checks responses for each method. PostgreSQL runs also check
the SQL counts and the final table. Each CRUD rate uses five phases with
equal request counts. Pipelined GET8 is separate. Compare changes within
the same round and connection count. A lead over another adapter is
independent of a change against the release.

The focused report also shows the wall time spent on each method across
all four rounds. Use the saved seconds to see whether a faster read path
offsets slower writes. These totals include every timed CRUD window.
Compare tail latency by method, since a mean of percentiles cannot
describe the whole request population.

These handlers use direct pool acquisition and one statement per
database request. They do not exercise batch writes or optional admission
policies. Rerun with the intended policy before attributing a change to it.

## Profile ordinary CRUD in Docker

Run the following independently of other measurements, with
`JETHTTP_BASELINE_DIR` and `JETHTTP_FOCUS` unset. Select 8 or 128 connections.

```sh
JETHTTP_CPU_PROFILE=8 bash scripts/perf/crud/run.sh --cross
JETHTTP_CPU_PROFILE=128 bash scripts/perf/crud/run.sh --postgres64
```

The client sends four cycles of POST, GET, PUT, PATCH and DELETE over
persistent sockets and checks each response. The CPU profile samples the
JetHTTP server process, including startup, the handler and any database
driver. Time waiting on the network and CPU spent in PostgreSQL require
separate measurements. Read `top.txt` for direct CPU costs and
`cumulative.txt` for call paths. Parent and child costs overlap.
Profiles stay under `bin/perf/jet-cpu.*` outside the comparison journal.
Rerun without profiling to measure changes in throughput or latency.
