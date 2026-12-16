# Memory after a burst of medium responses

16 December 2026 · Apple M2 · macOS arm64 · Go 1.27.5

The experimental Read HTTP/1.1 server previously kept a 32 KiB response
buffer on each connection after traffic returned to short replies. With
256 connections that accounts for 8 MiB of live heap. The candidate drops
oversized connection buffers after 32 consecutive small responses. There is
no background timer or forced collection. An inactive connection keeps its
storage until activity resumes or the connection closes.

## Method

Both local builds used the same soak harness. The baseline used
`readhttp/response.go` from `7a1f165` and the candidate included the buffer
change. Both intentionally report the same dirty revision. File names
identify which binary produced each report.

Each run used a fresh server process with four Go processors and a separate
generator with eight. All traffic went over IPv4 loopback. On 256 persistent
connections the client checked the status, length and bytes of 32 KiB text
responses during preflight and a five-second warmup. It then requested
128-byte responses for four five-second windows at 20,000 scheduled starts
per second. The warmup is excluded from all totals. First response time is
reported separately after the first TCP connect.

The constrained runs applied a 20 MiB soft Go memory limit only to the
server. The controls used the default Go settings. No production settings
changed. There were three runs per build and setting. The order under
pressure was before, after, after, before, before, after. The control order
was after, before, before, after, after, before.

## Results

Live heap is the final sample of objects reachable at the most recent GC.
GC counts and pauses are totals for the measured 20 seconds. RTT p99 is
the median of the four window p99 values, including body verification.
Missed starts are generator slots skipped when at least 10 ms late.
Each row has 400,000 scheduled starts.

| Server limit | Build | First µs | Live MiB | GC cycles | Pause ms | RTT p99 µs | Missed |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 20 MiB | Before 1 | 695.6 | 10.34 | 3855 | 130.79 | 103.2 | 298 |
| 20 MiB | Before 2 | 119.0 | 10.34 | 1184 | 29.81 | 67.9 | 478 |
| 20 MiB | Before 3 | 150.3 | 10.35 | 3925 | 121.22 | 71.7 | 197 |
| 20 MiB | After 1 | 620.7 | 2.35 | 146 | 4.17 | 42.5 | 89 |
| 20 MiB | After 2 | 114.9 | 2.36 | 93 | 3.20 | 74.2 | 475 |
| 20 MiB | After 3 | 126.6 | 2.37 | 96 | 2.90 | 43.3 | 92 |
| Default | Before 1 | 2065.8 | 10.32 | 21 | 0.70 | 40.2 | 239 |
| Default | Before 2 | 1485.8 | 10.32 | 21 | 0.88 | 75.7 | 916 |
| Default | Before 3 | 119.9 | 10.32 | 21 | 0.65 | 38.8 | 50 |
| Default | After 1 | 324.0 | 2.34 | 77 | 2.54 | 67.6 | 833 |
| Default | After 2 | 1736.8 | 2.35 | 77 | 2.56 | 42.7 | 0 |
| Default | After 3 | 123.6 | 2.35 | 78 | 2.60 | 40.1 | 97 |

Of 4,800,000 scheduled starts, 4,796,236 completed with verified responses.
The generator skipped 3,764 starts. No verification failed.

Median live heap fell about 77% in both settings. The last sample under
pressure fell from 10.34 to 2.36 MiB. With the 20 MiB limit, median total
GC pause time fell from 121.22 to 3.20 ms per 20 seconds and median cycles
fell from 3,855 to 96. Several baseline windows exceeded the retained GC
history, so per-request overlap counts cannot explain the observed latency.
Cycle and pause totals use cumulative counters.

With default settings the smaller live heap also reduced the growth budget
for the next collection. Median GC cycles rose from 21 to 77, with 0.70 ms
versus 2.56 ms of total pauses per 20 seconds. Median RTT p99 rose from
40.2 to 42.7 µs. The latency ranges overlap. Three runs per build cannot
establish a general latency improvement. Allocation traffic stayed close
to 536 bytes per verified small response. The gain is in retained memory.

## Reproduce locally

Run from the repository root in a checkout that includes the new soak flags.
The overlay keeps the harness identical across builds.

```sh
set -eu
unset GOMEMLIMIT GOGC
work=$(mktemp -d)
git show 7a1f165:readhttp/response.go > "$work/response.go"
printf '{"Replace":{"%s/readhttp/response.go":"%s/response.go"}}' "$PWD" "$work" > "$work/old.json"
go build -overlay="$work/old.json" -o "$work/before" ./cmd/perf/soak
go build -o "$work/after" ./cmd/perf/soak

run_burst() {
  GOMAXPROCS=8 "$work/$1" -burst -workers 256 -rate 20000 -windows 4 \
    -server-procs 4 -server-memory-mib "$2" -out "$work/$1-$2-$3.json"
}
run_burst before 20 1
run_burst after 20 1
run_burst after 20 2
run_burst before 20 2
run_burst before 20 3
run_burst after 20 3
run_burst after 0 1
run_burst before 0 1
run_burst before 0 2
run_burst after 0 2
run_burst after 0 3
run_burst before 0 3
"$work/after" -report "$work/after-20-1.json"
```

Repeat on the intended host and keep the client separate from unrelated
loads. These results apply to this change in response sizes on the Read
backend. Other workloads and the standard HTTP server need their own runs.
