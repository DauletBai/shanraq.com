#!/usr/bin/env bash
# Hold the generator at two execution slots and alternate the server budget.
set -euo pipefail
cd "$(dirname "$0")/../.."
export GOWORK=off GOPROXY=off GOMAXPROCS=2
mkdir -p bin/perf
go build -o bin/perf/soak ./cmd/perf/soak
out=$(mktemp -d bin/perf/scheduler.XXXXXXXX)
for run in single1 dual1 dual2 single2; do
  procs=1
  if [[ $run == dual* ]]; then procs=2; fi
  echo "$run (server GOMAXPROCS=$procs)"
  bin/perf/soak -server-procs "$procs" -workers 128 -rate 60000 \
    -windows 3 -out "$out/$run.json"
done
echo "Reports in $out"
