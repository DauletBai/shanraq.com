#!/usr/bin/env bash
# Profile the application and TCP workloads separately. The TCP client
# shares a process with the server, so filter summaries by server stack.
set -euo pipefail
cd "$(dirname "$0")/../.."
export GOWORK=off GOPROXY=off
out=bin/perf/http-profile
mkdir -p "$out"
binary="$out/http.test"
go test -c -o "$binary" ./cmd/perf

profile() {
    local name=$1 bench=$2 focus=$3
    local dir="$out/$name"
    mkdir -p "$dir"
    "$binary" -test.run '^$' -test.bench "$bench" -test.cpu=4 -test.benchtime=5s \
        -test.cpuprofile="$dir/cpu.pprof" -test.memprofile="$dir/memory.pprof" |
        tee "$dir/run.txt"
    grep -q '^Benchmark' "$dir/run.txt"
    local flags=(-top -nodecount=25 -relative_percentages -focus="$focus")
    go tool pprof "${flags[@]}" "$binary" "$dir/cpu.pprof" > "$dir/cpu.txt"
    go tool pprof "${flags[@]}" -cum "$binary" "$dir/cpu.pprof" > "$dir/cumulative.txt"
    go tool pprof "${flags[@]}" -alloc_space "$binary" "$dir/memory.pprof" > "$dir/bytes.txt"
    go tool pprof "${flags[@]}" -alloc_objects "$binary" "$dir/memory.pprof" > "$dir/objects.txt"
    for report in cpu cumulative bytes objects; do
        grep -q 'flat%' "$dir/$report.txt" || { echo "Empty $report profile for $name" >&2; exit 1; }
    done
}
profile handler '^BenchmarkUnifiedHandler$/^GetJSON$' 'BenchmarkUnifiedHandler'
profile tcp '^BenchmarkProductionHTTP$/^Standard$/^Warm$' 'net/http\.\(\*conn\)\.serve$'
echo "HTTP profiles and summaries in $out"
