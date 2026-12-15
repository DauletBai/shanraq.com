#!/usr/bin/env bash
# Resolve third-party packages only in this disposable module.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-compare.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
export GOWORK=off
cp "$root"/cmd/perf/{workload,load}.go "$work/"
if [[ ${1:-} == --independent ]]; then
  shift
  cp "$root/scripts/perf/independent.go.tmpl" "$work/main.go"
  cp "$root/scripts/perf/items.go.tmpl" "$work/items.go"
  if [[ -n $(git -C "$root" status --porcelain) ]]; then
    echo "Commit local changes before recording a reproducible comparison." >&2
    exit 1
  fi
  export GOMAXPROCS=2
  BENCH_REVISION=$(git -C "$root" rev-parse HEAD)
  export BENCH_REVISION BENCH_FRAMEWORK="$BENCH_REVISION"
  export BENCH_CPU=$(awk -F ': ' '/^model name/{print $2;exit}' /proc/cpuinfo 2>/dev/null || sysctl -n machdep.cpu.brand_string)
else
  cp "$root"/cmd/perf/{main,report}.go "$work/"
fi
cp "$root/scripts/perf/frameworks.go.tmpl" "$work/frameworks.go"
(
  cd "$work"
  go mod init example.com/compare
  go mod edit -require=shanraq.com@v0.0.0 -replace="shanraq.com=$root"
  pins=(github.com/gin-gonic/gin@v1.12.0 github.com/gofiber/fiber/v3@v3.7.0
    go.laravel.com@v0.3.0
    github.com/goravel/framework@v1.18.1 github.com/goravel/gin@v1.18.1
    github.com/labstack/echo/v5@v5.5.0 github.com/go-chi/chi/v5@v5.5.0)
  for pin in "${pins[@]}"; do go mod edit -require="$pin"; done
  # Goravel imports the pre-1.0 logging API. Use its compatible telemetry
  # family only in the disposable module. No tracing or exporters are enabled.
  for module in '' /metric /trace /sdk /sdk/metric /exporters/otlp/otlptrace /exporters/otlp/otlptrace/otlptracehttp; do
    go mod edit -replace="go.opentelemetry.io/otel$module=go.opentelemetry.io/otel$module@v1.45.0"
  done
  go mod edit -replace=go.opentelemetry.io/otel/log=go.opentelemetry.io/otel/log@v0.20.0
  go build -mod=mod -p 2 -ldflags="-s -w" -o compare .
  if [[ ${BENCH_FRAMEWORK:-} != "" ]]; then
    go version -m compare > "$root/bin/perf/modules.txt"
    grep -Fq "$(printf '=>\t%s\t' "$root")" "$root/bin/perf/modules.txt" || {
      echo "Shanraq was not built from this checkout" >&2
      exit 1
    }
    # Reject silent upgrades of directly compared modules.
    for pin in "${pins[@]}"; do
      grep -Fq "$(printf 'dep\t%s\t%s\t' "${pin%@*}" "${pin#*@}")" "$root/bin/perf/modules.txt" || {
        echo "Unexpected dependency version for $pin" >&2
        exit 1
      }
    done
  fi
)
"$work/compare" "$@"
