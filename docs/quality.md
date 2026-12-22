# Framework quality audit

Run `make check-jethttp` for the native server. It checks dependencies
and runs the request tests with the race detector. The polling allocation
budgets run three times in a separate uninstrumented build. Use
[the CRUD protocol](jethttp.md#verify-locally) for throughput and latency.

## Historical audit

13 December 2026 · baseline `beb99f2` · Go 1.27.5 · macOS ARM64 · PostgreSQL 16.10

**Recommendation.** Continue with a release candidate for controlled evaluation.
The issues reproduced below have regression tests. The project uses the
[MIT license](../LICENSE). Test the packaged CLI on the remaining target
systems before public distribution.
The review covers the framework, its generator and local integrations. It does
not certify any application's access policy, infrastructure or capacity.

## Framework stabilization

The main module tests exercised **3,148 of 3,782 public library statements
(83.2%)**, up from 76.7% at `b63a93f`. These tests run without a PostgreSQL
server or an external mail account. The public API reference is unchanged
since that audit.

| Package | Previous | Current | Scenarios exercised |
| --- | ---: | ---: | --- |
| `distributed` | 12.5% | 92.7% | Lock contention, transaction rollback, idempotency, retention, cursor gaps, handler panic and listener reconnect |
| `queue` | 50.0% | 100.0% | Expired leases, retries, backoff limits, database errors, cancellation and job routing |
| `mail` | 55.6% | 95.3% | Template errors, interrupted MIME writes, TLS, authentication, rejection and connection loss |

`make audit` and CI require at least 90% statement coverage in each of
these three packages. The tests use an [internal SQL driver](../internal/sqltest/db.go)
to check the order of database operations and simulate failures. Virtual
time makes retry and lease tests independent of machine speed.

The PostgreSQL tests measure execution through pgx separately. On PostgreSQL
16.10, `make test-repositories` covered 62.9% of `queue` and
`make test-distributed` covered 83.3% of `distributed` in the main cluster
run. The profiles are `bin/audit/queue-postgres.out` and
`bin/audit/distributed-postgres.out`. They overlap with the main module
tests and exclude child processes and the separate restart check.

**Mail delivery change.** A loopback SMTP test reproduced a false failure
when the server accepted a message and disconnected during QUIT. The sender
now reports success in that case. Failure before the final DATA response
still returns an error. See [delivery and retries](notifications.md#retries-and-recurring-jobs)
for the remaining risk of duplicate delivery.

## Findings and upgrade notes

| Priority | Observation | Resolution and evidence |
| --- | --- | --- |
| High | A custom server could construct `Handler` with production enabled and no allowed hosts. `Run` already rejected that configuration. | `Handler` now panics during construction, consistent with invalid middleware settings. Load configuration through `config.LoadHTTP` to receive an error instead. See [the startup test](../http_test.go). |
| High | The generator accepted PostgreSQL system column names. A migration for `shipments ctid:string` failed on PostgreSQL 16.10. | Reject all six names before writing files. See [schema tests](../internal/scaffold/schema_test.go), [CLI tests](../cmd/shnrq/main_test.go) and [PostgreSQL system columns](https://www.postgresql.org/docs/16/ddl-system-columns.html). |
| Medium | Generated string fields accepted NUL in memory. PostgreSQL [text](https://www.postgresql.org/docs/16/datatype-character.html) cannot store it. | Both generated route families reject NUL with HTTP 422 and `invalid_text`. [The development test](../scripts/test-dev.sh) verifies that the collection stays empty. In existing resources add `validation.Text` after `validation.Required` in `Validate`. |
| Medium | A problem with invalid UTF-8 in a field code could send HTTP 422 and a truncated JSON document. | Encode the complete document before committing the status. On encoding failure return a generic HTTP 500 problem. See [the response tests](../api/api_test.go). |
| Medium | In-memory sorting allocated temporary values on each comparison of string keys and large IDs. | Compare both values inside a typed closure. [Pagination tests](../api/search_test.go) cover ties, Unicode, both directions and all three column types. |

No existing exported signature changed in the comparison of `go doc -all`
output. The new function is `validation.Text(string) string`. Existing
applications own their generated files. Updating the framework does not
rewrite validators, SQL or application handlers.

## Architecture and tests

The module has **22 public library packages**. Their non-standard import
closure contains those packages and `internal/webpolicy`. The core imports
configuration, observation and HTTP policy. CLI tooling, examples and
application-selected database drivers stay outside the public library
dependency graph. The integration harness imports pgx in a disposable module.

The initial main module test run exercised **2,901 of 3,780 statements (76.7%)** in
the public library. Coverage includes library calls from other package tests.
The root package reached 83.9%, API 90.1%, auth 71.3% and security 98.0%.
These percentages describe executed statements. They do not measure the
strength of the assertions.

The following checks exercise behavior beyond the coverage profile.

- The developer and production scripts build a separate application, test
  reload and recovery, check route visibility and exercise graceful shutdown.
- The real-time test delivered 2,560 ordered messages over 128 connections.
- PostgreSQL tests exercise migrations, seeds, rollback, concurrent claims,
  leases, restart recovery and distributed consumers. The [service tests](../scripts/perf/services_test.go.tmpl)
  call Go adapters for session invalidation, token revocation, cross-pool
  cache invalidation and deduplicated job delivery.
- The [release test](../scripts/test-release.sh) compares native kit checksums
  and builds an application from the extracted files offline.

## Search benchmark

Medians of five 500 ms runs per case on an Apple M2 with one Go execution
thread. Both revisions used the same benchmark and 1,000 immutable rows with
100 distinct names. The operation copies a snapshot, sorts it and returns
the first 50 rows plus one lookahead row. It excludes HTTP, cursor encoding
and database access.

| Sort | Baseline µs/op | Revised µs/op | Baseline allocations/op | Revised allocations/op |
| --- | ---: | ---: | ---: | ---: |
| ID ascending | 439.3 | 234.8 | 15,695 | 1 |
| Name descending | 736.4 | 294.8 | 20,630 | 1 |
| Boolean ascending | 287.6 | 269.1 | 1 | 1 |

The remaining allocation holds the 32,768-byte snapshot. The store still
sorts the full result in memory. Use indexed queries for production datasets.
Repeat the benchmark on the target machine and treat small differences as
noise until confirmed.

```sh
go test -run '^$' -bench '^BenchmarkMemorySearch$' -benchmem -benchtime=500ms -count=5 -cpu=1 ./api
```

To reproduce the baseline, copy only `api/search_test.go` into a separate
checkout of `beb99f2` and run the same command there.

## Repeating the audit

Run `make audit` from the framework root with Bash and Go. It runs formatting,
module, vet, build and race checks, verifies library import boundaries and
generates the following files under `bin/audit/`.

| File | Use |
| --- | --- |
| `packages.txt`, `dependencies.txt` | Inspect public packages and their transitive non-standard imports. |
| `api.txt` | Compare public declarations and documentation across revisions. |
| `coverage.out`, `functions.txt`, `statements.txt` | Inspect statement coverage by source location, function and package. |

Run `go tool cover -html=bin/audit/coverage.out` for a local source view.
The [development checklist](../README.md#development) lists the separate
integration, release and performance checks. CI runs the audit on pushes
and pull requests.

## Remaining risks

1. Cross-builds verify build metadata. Exercise installation, generation
   and reload on each target OS and architecture before claiming support.
   The [release guide](releases.md) describes the manual publication step.
2. The mail tests use a loopback server. No live mail provider or S3
   service was contacted. Verify provider-specific behavior before deployment.
3. Production latency, failover objectives and throughput still need a
   representative workload and deployment. This review contains no
   cross-framework performance ranking.
