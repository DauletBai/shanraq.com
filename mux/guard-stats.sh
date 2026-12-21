#!/bin/sh
set -eu
for a in base change; do
  awk -v name="$a" '/^START /{on=($2==name); next}on' "$1/log" > "$1/$a.txt"
  test "$(grep -c '^BenchmarkLookup/' "$1/$a.txt")" -eq 120
  test "$(grep -c '^PASS' "$1/$a.txt")" -eq 12
done
(cd "$1" && "$2/benchstat" base.txt change.txt > benchstat.txt)
head -15 "$1/benchstat.txt"
