#!/usr/bin/env bash
# Go 1.27 on Unix. Use a direct TCP connection for tracing. A counting
# wrapper changes how net.Buffers writes to the socket.
set -euo pipefail
cd "$(dirname "$0")/../.."
export GOWORK=off GOPROXY=off
out=${TRACE_DIR:-bin/perf/network-trace}
umask 077
mkdir -p "$out"
go test -c "$@" -o "$out/http.test" ./cmd/perf
"$out/http.test" -test.run '^TestNetwork(IO|Transport)$' -test.cpu=4 -test.v > "$out/counters.txt"
grep 'data_reads=' "$out/counters.txt"
# Keep the transport, status and payload matrix in the Go test.
cases=$(sed -nE 's/^=== RUN +TestNetworkTransport\/([[:alnum:]-]+)$/\1/p' "$out/counters.txt")
if [[ -z $cases ]]; then
    echo 'No transport cases found in the test log.' >&2
    exit 1
fi
while IFS= read -r test; do
    trace="$out/$test.trace"
    "$out/http.test" -test.run "^TestNetworkTransport$/^$test$" -test.cpu=4 \
        -test.v -test.trace="$trace" > "$out/$test.txt"
    # Both TransitionStack and Stack can contain the same frames. Count
    # each transition once, requiring a matching syscall and server frame.
    go tool trace -d=parsed "$trace" | awk -v test="$test" '
        /^M=/ { active = ($0 ~ / Running->Syscall /); op = "" }
        active && $1 == "syscall.Read"  { op = "Read" }
        active && $1 == "syscall.Write" { op = "Write" }
        active && $1 == "internal/poll.(*FD).Writev" { op = "Writev" }
        active && op != "" && ($1 == "net/http.(*connReader).Read" ||
            $1 == "net/http.(*connReader).backgroundRead" ||
            $1 == "net/http.checkConnErrorWriter.Write" ||
            $1 == "shanraq.com/readhttp.(*Server).serveConn") {
            calls[op]++
            active = 0
        }
        END {
            if (!calls["Read"] || !(calls["Write"] + calls["Writev"])) {
                print "No matching server syscall stacks. Check the Go trace format and platform." > "/dev/stderr"
                exit 1
            }
            printf "%s read_entries=%d write_entries=%d writev_entries=%d\n", test, calls["Read"], calls["Write"], calls["Writev"]
        }'
done <<< "$cases"
