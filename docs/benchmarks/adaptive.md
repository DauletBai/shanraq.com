# Adaptive HTTP admission

Use `make perf-adaptive` to measure a single Shanraq application with the
[optional limiter](../production.md#adapt-to-a-shared-service) off and on.
The limiter schedules entry into HTTP handlers. It leaves TCP, Go runtime
settings and the default application path unchanged.

## Method

[Five local runs](adaptive-m2.txt) on 16 December 2026 used Go 1.27.5,
Apple M2, darwin/arm64, and a working tree based on `7a1f165`. The client
and server shared four Go processors. Each client waited for the previous
response before sending the next GET over HTTP/1.1 loopback. Every response
had to pass the status, JSON media type and body checks. A 503 invalidates
the sample. The harness used `shanraq.NewServer` and the same typed lookup
on both sides, without TLS, database or production logging.

Each case timed one initial connection through body verification. The warm
test created a separate client pool, performed one warmup lookup per
worker and timed the full request through response verification. Both
tests always ran the baseline first. Short runs, client CPU and startup
order can affect the results, particularly the first cold connection.
The tables use medians of the five samples, including the median of p99s.

## Small JSON response

Each case measured 16,384 requests. The minimum limit of 128 leaves
room for every client. This isolates the overhead of collecting samples
when there is no queue. Each cell lists the baseline followed by adaptive
admission.

| Clients | Cold µs | Responses/s | p99 µs |
| ---: | ---: | ---: | ---: |
| 1 | 386.7 / 133.8 | 24,227 / 24,445 | 88.25 / 69.33 |
| 32 | 120.8 / 125.6 | 120,348 / 124,184 | 883 / 862.9 |
| 128 | 143.1 / 133.0 | 126,080 / 124,744 | 2,718 / 2,739 |

Throughput at 32 clients rose by 3.2% and at 128 fell by 1.1%. These
samples do not establish a consistent speedup. Leave cheap routes outside
the limiter. The allocation guard checks the same two-object budget for
an uncontended lookup with and without the limiter.

## Changing capacity

A channel simulates a shared service with eight, then three, then eight
slots. Each call occupies one slot for a requested sleep of 1 ms. This
simulation measures the effect of queue placement. It does not predict
a particular database or provider. A single controller handles all three
phases with bounds 2–32, a 2 ms execution target, a 128-entry queue and
a one-second wait budget. Each phase uses 32 clients, 32 warmups and
2,048 timed requests. The initial cold request took 1,564 µs without the
limiter and 1,502 µs with it.

Peak counts include handlers waiting for a simulated service slot and
exclude requests still in the admission queue. The final limit is the
controller setting at the end of each phase.

| Service slots | Peak handlers off / on | Final limit | Responses/s off / on | p99 ms off / on |
| ---: | ---: | ---: | ---: | ---: |
| 8 | 32 / 11 | 9 | 6,842 / 6,401 | 5.234 / 10.700 |
| 3 | 32 / 9 | 3 | 2,495 / 2,516 | 14.174 / 13.997 |
| 8 | 32 / 11 | 9 | 6,840 / 6,623 | 5.087 / 8.214 |

During the capacity drop, the limiter held peak handler occupancy to
nine and preserved throughput within 1% of baseline. Initial growth
and recovery cost latency. A predictable resource with a known limit
may be better served by a fixed cap. Track client p99 and rejected work
alongside active handlers before making a deployment decision.

## Reproduce a capacity change on readhttp

Run the typed lookup with and without `GetBoundedJSONWithLimit`.
The following command alternates which variant runs first across four pairs.

```sh
for mode in false true true false false true true false; do
  go test -run '^$' -bench "^BenchmarkAdaptiveReadHTTP$/^adaptive=$mode$" \
    -cpu=2 -benchtime=2048x -count=1 ./cmd/perf || exit 1
done
```

Each run uses 32 closed-loop workers and a loopback `NewMixed` server
without the production monitor. The simulated service changes from
eight slots to three and back to eight. The limiter starts at two and
can grow to 32. It targets 2 ms, with at most 32 waiters and a one-second
wait budget. Each phase opens fresh connections and runs 32 warmups before
2,048 measured requests. The controller retains its history across phases.
The peak counts callbacks inside or waiting for the simulated service
during measurement. Compare that with the final limit, verified throughput
and end-to-end p99 including queue time. A transfer to the standard server,
a rejected request or an invalid response fails the benchmark.

This test measures pressure on a simulated dependency. Use the
[fixed-rate Docker comparison](../performance.md#compare-socket-readiness-strategies)
for the separate question of meeting arrival deadlines on a fast JSON route.
