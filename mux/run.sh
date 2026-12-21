#!/bin/sh
set -eu
export GOMAXPROCS=2
for a in base change; do
  "./$a" -test.run '^TestDispatch$' -test.v
done
i=1
while [ "$i" -le "${1:-12}" ]; do
  if [ $((i%2)) -eq 1 ]; then order='base change'; else order='change base'; fi
  for a in $order; do
    echo "START $a $i"
    "./$a" -test.run '^$' -test.bench '^BenchmarkLookup$' -test.benchmem -test.benchtime=180ms
  done
  i=$((i+1))
done
