#!/usr/bin/env bash
# Test a standard library change without writing to GOROOT.
set -euo pipefail
cd "$(dirname "$0")/../.."
mode=${1:-mux}
case $mode in
    mux) patches=(servemux-captures) ;;
    headers) patches=(response-headers) ;;
    both) patches=(servemux-captures response-headers) ;;
    requests) patches=(request-memory mime-values) ;;
    connections) patches=(http1-writer) ;;
    vector) patches=(http1-vector) ;;
    all) patches=(servemux-captures response-headers request-memory mime-values http1-writer http1-vector) ;;
    *) echo "Expected mux, headers, both, requests, connections, vector or all" >&2; exit 2 ;;
esac
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-http.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
export GOWORK=off GOPROXY=off
root=$(go env GOROOT)
# Toolchains downloaded by go may themselves live under the module cache.
export GOROOT="$root" PATH="$root/bin:$PATH" GOTOOLCHAIN=local GOMODCACHE="$work/modules"
go version
mkdir -p "$work/src/net/http"
for name in header request routing_tree routing_tree_test server server_test; do
    cp "$root/src/net/http/$name.go" "$work/src/net/http/"
done
packages=(net/http)
if [[ $mode == requests || $mode == all ]]; then
    mkdir -p "$work/src/net/textproto"
    cp "$root/src/net/textproto/reader.go" "$work/src/net/textproto/"
    packages+=(net/textproto net/http/httputil mime/multipart net/mail)
fi
for name in "${patches[@]}"; do
    patch="$PWD/contrib/go/$name.patch"
    (cd "$work" && git apply --check "$patch" && git apply "$patch")
done
python3 - "$root" "$work" <<'PY'
import json
from pathlib import Path
import sys

root, work = map(Path, sys.argv[1:])
tests = {"routing_capture_test.go", "response_snapshot_test.go", "http1_writer_test.go",
         "request_memory_test.go", "reader_values_test.go"}
for build in ("stock", "candidate"):
    files = {str(root / p.relative_to(work)): str(p)
             for p in (work / "src/net").glob("*/*.go")
             if build == "candidate" or p.name in tests}
    (work / (build + ".json")).write_text(json.dumps({"Replace": files}))
PY

go test -overlay="$work/candidate.json" -count=1 "${packages[@]}"
go test -overlay="$work/candidate.json" -count=1 . ./observe ./internal/respond ./readhttp ./cmd/perf
if [[ ${RACE:-0} == 1 ]]; then
    go test -overlay="$work/candidate.json" -race -count=1 -run 'Header|Response|Trailer|Hijack|ServeMux|Snapshot|TypedLookup|Request|MIME|Connect|HTTP1Writer|HTTP1Vector' "${packages[@]}" .
fi
for build in stock candidate; do
    echo "$build"
    flags=(-overlay="$work/$build.json" -cpu=2 -benchmem -count="${COUNT:-3}" -benchtime="${BENCHTIME:-250ms}")
    if [[ $mode == vector || $mode == all ]]; then
        go test "${flags[@]}" -run '^TestNetworkTransport$' -bench '^BenchmarkNetworkTransfer$' ./cmd/perf
        if [[ ${TRACE:-0} == 1 ]]; then
            TRACE_DIR="${TRACE_DIR:-bin/perf/network-trace}/$build" bash scripts/perf/network-trace.sh -overlay="$work/$build.json"
        fi
    fi
    if [[ $mode == connections || $mode == all ]]; then
        SHANRAQ_CONNECTION_BUFFERS=1 go test "${flags[@]}" -v -run '^TestConnectionBuffers$' ./cmd/perf
    fi
    if [[ $mode == requests || $mode == all ]]; then
        go test "${flags[@]}" -run '^Test(RequestMemoryParsing|MIMEValueRuns)$' -bench '^Benchmark(RequestMemory|ReadRequest.*)$' net/textproto net/http
        SHANRAQ_IDLE_MEMORY=1 go test "${flags[@]}" -v -run '^TestIdleRequestMemory$' ./cmd/perf
    fi
    go test "${flags[@]}" -run '^Test(ServeMuxWildcardCaptures|ResponseHeaderSnapshot|HTTP1WriterLifecycle)$' -bench '^Benchmark(ServeMuxCaptures|ResponseHeaderSnapshot)$' net/http
    go test "${flags[@]}" -run '^TestTypedLookupTransports$' .
    go test "${flags[@]}" -run '^$' -bench '^BenchmarkUnifiedHandler$|^BenchmarkTypedProductionHTTP$' ./cmd/perf
done
if [[ -n ${PAIR_REPORT:-} ]]; then
    bash scripts/perf/pair.sh --http-overlay "$work/candidate.json" "$PAIR_REPORT"
fi
