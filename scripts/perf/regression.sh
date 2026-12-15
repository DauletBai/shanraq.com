#!/usr/bin/env bash
# Compile the same workloads against the comparison commit and working tree.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
cd "$root"
export GOWORK=off GOPROXY=off GOTOOLCHAIN=local
ref=$(git rev-parse --verify --end-of-options "${PERF_BASE:-HEAD^}^{commit}")
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-regression.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/base" "$work/harness" bin/perf
git archive "$ref" | tar -xf - -C "$work/base"
cp cmd/perf/*.go "$work/harness/"
(
  cd "$work/harness"
  go mod init example.com/regression
  go mod edit -require=shanraq.com@v0.0.0
  go mod edit -replace="shanraq.com=$work/base"
  go build -o "$work/before" .
  go mod edit -replace="shanraq.com=$root"
  go build -o "$work/after" .
)
# Keep the two builds close in time when host load or CPU frequency changes.
# Start fresh reports, then rotate the leading build and the first case.
args=(-requests 10000 -warmup 500 -workers 8)
echo "Reference commit $ref vs working tree"
for round in 1 2 3 4 5; do
  if ((round % 2)); then order=(before after); else order=(after before); fi
  for build in "${order[@]}"; do
    echo "Round $round: $build"
    if [[ $build == before ]]; then
      "$work/before" "${args[@]}" -runs "$round" -out bin/perf/reference.json
    elif ((round == 5)); then
      "$work/after" "${args[@]}" -runs "$round" -out bin/perf/candidate.json \
        -baseline bin/perf/reference.json -tolerance "${PERF_TOLERANCE:-50}"
    else
      "$work/after" "${args[@]}" -runs "$round" -out bin/perf/candidate.json
    fi
  done
  if ((round == 1)); then args+=(-resume); fi
done
