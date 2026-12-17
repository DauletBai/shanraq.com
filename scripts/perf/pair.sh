#!/usr/bin/env bash
# Compare two Shanraq revisions offline, rotating the first server each round.
set -euo pipefail
cd "$(dirname "$0")/../.."
export GOWORK=off GOPROXY=off GOTOOLCHAIN=local GOMAXPROCS=2
ref=$(git rev-parse --verify --end-of-options "${PERF_BASE:-HEAD^}^{commit}")
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-pair.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/base" "$work/harness" bin/perf
git archive "$ref" | tar -xf - -C "$work/base"
cp cmd/perf/{workload,load}.go "$work/harness/"
cp scripts/perf/independent.go.tmpl "$work/harness/main.go"
cp scripts/perf/items.go.tmpl "$work/harness/items.go"
cp scripts/perf/pair.go.tmpl "$work/harness/pair.go"
case ${1:-} in
  "") adapter=standard; set -- bin/perf/pair.json ;;
  --production) adapter=production; set -- bin/perf/production-pair.json ;;
  --read) adapter=read; set -- -scale bin/perf/read-stability.json ;;
  *) echo "Expected --production, --read or no arguments" >&2; exit 2 ;;
esac
cp "scripts/perf/pair_$adapter.go.tmpl" "$work/harness/adapter.go"
root=$PWD
(
  cd "$work/harness"
  go mod init example.com/pair
  go mod edit -require=shanraq.com@v0.0.0 -replace="shanraq.com=$work/base"
  go build -trimpath -o "$work/reference" .
  go mod edit -replace="shanraq.com=$root"
  go build -trimpath -o "$work/candidate" .
)
BENCH_CPU=$(awk -F ': ' '/^model name/{print $2;exit}' /proc/cpuinfo 2>/dev/null || sysctl -n machdep.cpu.brand_string)
BENCH_REVISION=$(git rev-parse HEAD)
if ! git diff --quiet HEAD -- || [[ -n $(git ls-files --others --exclude-standard) ]]; then
  BENCH_REVISION+=-dirty
fi
export BENCH_CPU BENCH_REVISION BENCH_REFERENCE="$ref"
echo "Reference $ref vs candidate $BENCH_REVISION"
"$work/candidate" "$@"
