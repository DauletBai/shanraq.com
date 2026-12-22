# Local Database Updates comparison

Run `make perf-jethttp-updates` on an eight-vCPU Linux Docker engine or
Docker Desktop. Use Bash, Go 1.27.5, Git, Python 3, OpenSSL and curl.
The command downloads public dependencies and builds an Ubuntu 24.04
wrk client. It creates a private network and a disposable PostgreSQL
17 volume. It does not publish a port or accept an external database.
Keep the host idle. Results go to `bin/perf/tfb.*/`.

## Reference and scope

[Round 23](https://www.techempower.com/blog/tag/round-23/) used dedicated
server hardware. This local comparison uses one shared host. The
[official data](https://www.techempower.com/benchmarks/results/round23/ph.json)
identify commit `523534bb61450e3522d775a749ad060753e26e3a`.
The runner checks the Git blob IDs of the original query.sh and
postgresql.conf before using them. To reuse an offline copy,
set TFB_REF to a directory containing those two files.

* [Fiber implementation](https://github.com/TechEmpower/FrameworkBenchmarks/blob/523534bb61450e3522d775a749ad060753e26e3a/frameworks/Go/fiber/src/server.go).
  Each HTTP request reads q random World rows from 10,000 via individual
  parameterized selects, assigns random numbers, sorts by id, sends a pgx
  batch of q updates and returns the JSON array. One request means q reads
  and q updates. Neither the number of SQL statements nor a sequential
  POST/GET/PUT/PATCH/DELETE average is a comparable rate.
* [Load script](https://github.com/TechEmpower/FrameworkBenchmarks/blob/523534bb61450e3522d775a749ad060753e26e3a/toolset/wrk/query.sh).
  Primer at q=2 for 5 seconds with eight connections. Warm-up at q=2
  for 15 seconds with 512 connections. Then q=1,5,10,15,20 at 512
  connections for 15 seconds each. The client uses its available vCPUs.
* [Database settings](https://github.com/TechEmpower/FrameworkBenchmarks/blob/523534bb61450e3522d775a749ad060753e26e3a/toolset/databases/postgres/postgresql.conf).
  The runner passes the settings only to the disposable container.
  Asynchronous commit can acknowledge writes before WAL reaches disk.
  Keep this profile separate from durable CRUD results.

Both stacks share one Go binary, SQL, pgx 5.13.0, JSON encoding, query
timeout, error handling and a common two-process SO_REUSEPORT launcher.
Each worker uses one Go scheduler thread and a five-connection pool.
The runner verifies Fiber 3.7.0 and pgx 5.13.0 in the compiled binary. The original build targeted Go
1.23 and GOAMD64=v3. Here both adapters use the local Go toolchain
and Docker architecture. Each stack retains its native HTTP parsing,
response headers and validation. The client uses CPUs 2–5, workers
share CPUs 0–1, and the database uses 6–7. They communicate over an
internal Docker bridge. The same seeded table is recreated before each
run in Fiber, JetHTTP, JetHTTP, Fiber order.

Verify the individual rounds, error checks and SQL audit before drawing
conclusions. Two measurements per adapter are exploratory. This is
a local adaptation of one workload, with no official TechEmpower score.

## Resource monitoring

The runner samples Docker CPU, memory, block I/O and network counters
for the isolated benchmark network in `resources.log` roughly every 15
seconds. On macOS this includes host CPU, disk throughput, memory
pressure, swap counters, power source and thermal warnings. A critical
pressure sample prevents the next round or final report. Check the
timestamps before comparing samples. Short spikes can go unseen and
host counters include other applications. Treat swap usage as a gauge
and changes in Swapins and Swapouts as activity.
