#!/usr/bin/env bash
# Optional diagnostic for Go 1.27 on Unix. Only the test server wraps its
# connections. The timed benchmarks run without tracing or counters.
set -euo pipefail
cd "$(dirname "$0")/../.."
export GOWORK=off GOPROXY=off
out=bin/perf/network-trace
mkdir -p "$out"
go test -c -o "$out/http.test" ./cmd/perf
for size in 128 4096 8192 16384 65536; do
    trace="$out/$size.trace"
    "$out/http.test" -test.run "^TestNetworkIO$/^bytes=$size$" -test.cpu=4 \
        -test.v -test.trace="$trace" > "$out/$size.txt"
    grep "body=$size " "$out/$size.txt"
    # Both TransitionStack and Stack can contain the same frames. Count
    # each transition once, requiring a matching syscall and server frame.
    go tool trace -d=parsed "$trace" | awk -v size="$size" '
        /^M=/ { active = ($0 ~ / Running->Syscall /); op = "" }
        active && $1 == "syscall.Read"  { op = "Read" }
        active && $1 == "syscall.Write" { op = "Write" }
        active && op != "" && $1 == "shanraq.com/cmd/perf.(*countedConn)." op {
            calls[op]++
            active = 0
        }
        END {
            if (!calls["Read"] || !calls["Write"]) {
                print "No matching server syscall stacks. Check the Go trace format and platform." > "/dev/stderr"
                exit 1
            }
            printf "body=%d read_entries=%d write_entries=%d\n", size, calls["Read"], calls["Write"]
        }'
done
