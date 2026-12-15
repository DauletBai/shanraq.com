#!/usr/bin/env bash
# Replay identical TCP transfers against two revisions without a client pool.
set -euo pipefail
cd "$(dirname "$0")/../.."
export GOWORK=off GOPROXY=off GOTOOLCHAIN=local GOMAXPROCS=4
filter=
case ${1:-} in
  "") name=tail; bench=BenchmarkPersistentTail; count=16384 ;;
  --transport) name=transport; bench=BenchmarkHTTPTransport; count=4096 ;;
  --small) name=small; bench="(BenchmarkHTTPTransport|BenchmarkRequestLifecycle)"; filter='/^(GET-256|JSON)$'; count=32768 ;;
  *) echo "Expected --small, --transport or no arguments" >&2; exit 2 ;;
esac
ref=$(git rev-parse --verify --end-of-options "${PERF_BASE:-HEAD^}^{commit}")
rev=$(git rev-parse HEAD)
if [[ -n $(git status --porcelain) ]]; then rev+=-dirty; fi
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-tail.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/base" bin/perf
git archive "$ref" | tar -xf - -C "$work/base"
if [[ "$name" == small ]]; then cp readhttp/lifecycle_bench_test.go "$work/base/readhttp/"; fi
cp readhttp/tail_test.go "$work/base/readhttp/"
(cd "$work/base" && go test -c -o "$work/reference" ./readhttp)
go test -c -o "$work/candidate" ./readhttp
{
  echo "Benchmark $bench, $count requests per batch"
  echo "Reference $ref"
  echo "Candidate $rev"
  go version
  for round in {1..8}; do
    if ((round % 2)); then order=(reference candidate); else order=(candidate reference); fi
    for build in "${order[@]}"; do
      echo "# round $round $build"
      "$work/$build" -test.run '^$' -test.bench "^${bench}\$${filter}" \
        -test.benchtime="${count}x" -test.benchmem -test.cpu=4
    done
  done
} | tee "$work/tail.txt"
cp "$work/tail.txt" "bin/perf/$name.txt"
