# Request copies on monitored GetJSON routes

17 December 2026 · Apple M2 · darwin/arm64 · Go 1.27.5 · GOMAXPROCS=2 · AC power

## Typed routes only

The default server allocated about 320 fewer bytes per successful request
on both endpoints. That saved one allocation and about 11% of server
allocation volume. Median warm throughput changed by +0.36% for one item
and −0.12% for the list. The ranges overlap. These measurements do not
establish a sustained throughput gain.

| Server | GET route | Build | First response µs | Warm req/s, min / median / max | p99 µs | B/req | Allocations/req |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: |
| shanraq net/http | `/items/42` | Before | 274.2 | 93,462 / 105,887 / 107,565 | 267.7 | 2,879 | 21.05 |
| shanraq net/http | `/items/42` | After | 265.1 | 99,155 / 106,273 / 108,321 | 268.9 | 2,559 | 20.04 |
| shanraq net/http | `/items` | Before | 269.4 | 74,582 / 104,836 / 107,219 | 270.4 | 2,863 | 20.05 |
| shanraq net/http | `/items` | After | 261.9 | 93,577 / 104,709 / 106,759 | 267.7 | 2,543 | 19.05 |
| shanraq readhttp | `/items/42` | Before | 250.0 | 115,836 / 123,917 / 125,534 | 247.8 | 1,141 | 6.07 |
| shanraq readhttp | `/items/42` | After | 256.4 | 96,577 / 123,033 / 126,062 | 247.8 | 1,141 | 6.07 |
| shanraq readhttp | `/items` | Before | 258.0 | 93,256 / 122,410 / 124,491 | 251.5 | 1,117 | 5.07 |
| shanraq readhttp | `/items` | After | 257.0 | 110,884 / 122,638 / 125,836 | 245.2 | 1,117 | 5.07 |

## Mixed routers

The original three runs of `PERF_BASE=60c8bd8 make perf-mixed-pair`
registered ordinary handlers for `POST /items` and `GET /other/{id}`.
Only the two typed GET endpoints received network traffic in this table.
The current harness also measures the ordinary GET separately. Save
`bin/perf/mixed-pair.json` before the next run overwrites it.

| Server | GET route | Build | First response µs | Warm req/s, min / median / max | p99 µs | B/req | Allocations/req |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: |
| shanraq net/http | `/items/42` | Before | 272.8 | 71,795 / 105,394 / 107,222 | 268.8 | 2,879 | 21.05 |
| shanraq net/http | `/items/42` | After | 268.8 | 75,434 / 104,292 / 106,764 | 274.4 | 2,559 | 20.04 |
| shanraq net/http | `/items` | Before | 272.6 | 85,989 / 103,258 / 106,990 | 272.3 | 2,863 | 20.05 |
| shanraq net/http | `/items` | After | 273.8 | 72,663 / 103,704 / 106,490 | 272.6 | 2,543 | 19.05 |
| shanraq readhttp | `/items/42` | Before | 264.0 | 106,138 / 123,169 / 129,007 | 248.8 | 1,141 | 6.07 |
| shanraq readhttp | `/items/42` | After | 261.6 | 88,765 / 122,936 / 127,691 | 250.3 | 1,141 | 6.07 |
| shanraq readhttp | `/items` | Before | 264.3 | 83,413 / 123,466 / 127,561 | 247.9 | 1,117 | 5.07 |
| shanraq readhttp | `/items` | After | 260.3 | 86,880 / 123,484 / 126,753 | 247.4 | 1,117 | 5.07 |

The default server saved one allocation per typed request. Its median
throughput moved −1.05% for one item and +0.43% for the list.

To isolate the cost of the path index, run
`go test -run '^$' -bench '^BenchmarkUnifiedHandler$/Mixed' -benchmem -cpu=2 -benchtime=250ms -count=9 ./cmd/perf`.
Comparing local builds immediately before and after enabling mixed routing,
the median typed handler time fell from 533.1 to 484.7 ns and allocations
fell from 556 to 236 B/op. The ordinary GET rose from 525.5 to 556.9 ns
with unchanged allocations (556 B/op). Measure both kinds of route when
evaluating a workload dominated by ordinary handlers.

### Single wildcard follow-up

This separate comparison starts with the mixed index already enabled.
The second build checks a lone wildcard prefix directly and dispatches
ordinary requests through the embedded ServeMux. Both builds used the
same benchmark code. The control has the same three routes as the mixed
router with an ordinary JSON handler in place of the typed lookup.
The multi-route case adds two more wildcard prefixes and a literal.

| Handler | Before, median ns/op | After, median ns/op | B/op | Allocations/op |
| --- | ---: | ---: | ---: | ---: |
| Ordinary GET control, `/other/42` | 530.0 | 533.5 | 556 | 3 |
| Mixed, `/other/42` | 551.5 | 541.1 | 556 | 3 |
| Mixed, `/items/42` | 487.4 | 485.8 | 236 | 2 |
| Multi-route, `/other/42` | 556.6 | 558.9 | 556 | 3 |
| Multi-route, `/items/42` | 496.2 | 505.5 | 236 | 2 |

The ordinary GET took 1.9% less time with one wildcard. Its median
remained 7.6 ns above the control. With three wildcard prefixes both
medians increased slightly. The ranges overlap. Allocation counts and
bytes per operation stayed the same in both builds.

For each build, run
`go test -run '^$' -bench '^BenchmarkUnifiedHandler$' -benchmem -cpu=2 -benchtime=250ms -count=3 ./cmd/perf`
three times. We alternated the starting build between pairs and pooled
all nine samples for each median.

The [raw follow-up data](mixed-dispatch-m2.json) include the handler
samples, source hashes and three network runs. Both local builds started
from the same working tree. The paired driver used a snapshot taken
before this change as its reference. Each network row pools 192 first
responses and 24 warm rounds with eight clients. Each route was measured
separately. The network router also registers a typed list endpoint.

| Server | GET route | Build | First response µs | Warm req/s, min / median / max | p99 µs |
| --- | --- | --- | ---: | ---: | ---: |
| shanraq net/http | `/items/42` | Before | 274.1 | 94,923 / 104,888 / 110,864 | 269.0 |
| shanraq net/http | `/items/42` | After | 266.5 | 68,946 / 104,458 / 106,446 | 268.6 |
| shanraq net/http | `/items` | Before | 275.6 | 76,262 / 104,073 / 105,799 | 269.9 |
| shanraq net/http | `/items` | After | 271.4 | 92,136 / 103,724 / 105,473 | 267.7 |
| shanraq net/http | `/other/42` | Before | 271.5 | 74,765 / 104,702 / 105,549 | 272.5 |
| shanraq net/http | `/other/42` | After | 267.1 | 100,514 / 103,671 / 106,902 | 271.6 |
| shanraq readhttp | `/items/42` | Before | 261.0 | 104,003 / 124,577 / 127,779 | 251.1 |
| shanraq readhttp | `/items/42` | After | 261.1 | 93,839 / 124,536 / 130,052 | 251.6 |
| shanraq readhttp | `/items` | Before | 261.7 | 105,714 / 123,697 / 128,804 | 251.3 |
| shanraq readhttp | `/items` | After | 258.2 | 92,957 / 123,860 / 127,814 | 246.1 |
| shanraq readhttp | `/other/42` | Before | 260.0 | 95,789 / 124,493 / 127,986 | 246.6 |
| shanraq readhttp | `/other/42` | After | 263.3 | 84,214 / 124,026 / 127,475 | 248.9 |

The default server's median first response fell by 4.2–7.6 µs across
the three routes. Warm throughput medians fell by 0.33–0.98%. The
experimental loopback server varied by −0.38% to +0.13%. These runs
show no consistent throughput gain. In these runs the loopback transport
used ordinary ServeHTTP dispatch. It now shares the typed lookup path
with the default server. Repeat the comparison before using these
figures for a new release.

## Scope

On a direct [typed router](../architecture.md#typed-get-routes), the
monitor supplies the request context to the callback after the usual
security checks. Go still owns HTTP parsing, connection management and
route selection. The monitor skips a shallow copy of the request on
successful lookups. Failures use a private clone to give error handlers
the matched pattern and parameter without changing an outer request.
Nonmatching paths may incur a second route search during normal dispatch.
The loopback read server already installs the context on an owned request.

All network tests exercise two GetJSON endpoints. The broader framework comparison
uses different handlers and excludes the production middleware. These
numbers cannot determine a ranking against another framework.

## Reproduction

Run `PERF_BASE=60c8bd8 make perf-lookup-pair` three times, saving
`bin/perf/lookup-pair.json` after each run. The [three raw reports](typed-lookup-m2.json)
compare that commit with the local working tree. Client and server run
in separate processes on the same host over HTTP/1.1. Each build uses
the same host allowlist, request IDs, security policy, response checks
and JSON bodies for one item and a list of 20.

The table pools all 24 warm rounds per row with eight clients. Each
round has 500 warmup requests followed by 10,000 measured requests.
Each peak is one round. The p99 column is the median of round p99s.
Memory counters include control traffic. The first response is the
median of 192 fresh connections to newly started servers, timed from
the client request through response validation. The raw reports also
include process launch times and single-client rounds.

Run `make perf-allocations` to check the separate in-memory handler
budget of two allocations for a monitored single-item lookup.
