#!/usr/bin/env bash
# Build one disposable application against two framework revisions or two encoder variants.
set -euo pipefail
cd "$(dirname "$0")/../.."
export GOWORK=off GOPROXY=off GOTOOLCHAIN=local GOMAXPROCS=2
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-generated.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir -p bin/perf
root=$PWD
mode=${1:-generated}
fixture=$mode
set -- "bin/perf/$mode.json"
case "$mode" in
  generated) ref="same checkout without json_gen.go" ;;
  routing|scale)
    fixture=routing
    if [[ $mode == scale ]]; then set -- -scale "$@"; fi
    ref=$(git rev-parse --verify --end-of-options "${PERF_BASE:-HEAD^}^{commit}")
    mkdir "$work/base"
    git archive "$ref" | tar -xf - -C "$work/base"
    ;;
  *) echo "Expected generated, routing or scale" >&2; exit 2 ;;
esac
go build -trimpath -o "$work/shnrq" ./cmd/shnrq
"$work/shnrq" new -local "$PWD" "$work/shop" example.com/compare
bench="$work/shop/bench"
mkdir "$bench"
cp cmd/perf/{workload,load}.go "$bench/"
for file in independent pair products "$fixture" generated_test; do
  cp "scripts/perf/$file.go.tmpl" "$bench/$file.go"
done
(
  cd "$work/shop"
  "$work/shnrq" resource products name:string price_tiyn:int64 active:bool
  if [[ $mode == generated ]]; then
    mv internal/products/json_gen.go "$work/"
  else
    go mod edit -replace="shanraq.com=$work/base"
  fi
  for variant in reference candidate; do
    if [[ $variant == candidate ]]; then
      if [[ $mode == generated ]]; then
        mv "$work/json_gen.go" internal/products/
      else
        go mod edit -replace="shanraq.com=$root"
      fi
    fi
    go build -trimpath -o "$work/$variant" ./bench
    go test -trimpath -c -o "$work/$variant.test" ./bench
  done
)
BENCH_CPU=$(awk -F ': ' '/^model name/{print $2;exit}' /proc/cpuinfo 2>/dev/null || sysctl -n machdep.cpu.brand_string)
BENCH_REVISION=$(git rev-parse HEAD)
if ! git diff --quiet HEAD -- || [[ -n $(git ls-files --others --exclude-standard) ]]; then
  BENCH_REVISION+=-dirty
fi
export BENCH_CPU BENCH_REVISION BENCH_REFERENCE="$ref"
echo "Reference $ref vs candidate $BENCH_REVISION"
for variant in reference candidate candidate reference; do
  echo "Handler benchmarks: $variant"
  "$work/$variant.test" -test.bench=. -test.benchtime=300ms -test.count=2
done
"$work/candidate" "$@"
