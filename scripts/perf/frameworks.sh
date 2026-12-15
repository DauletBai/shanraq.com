#!/usr/bin/env bash
# Resolve third-party packages only in this disposable module.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-compare.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
export GOWORK=off
cp "$root"/cmd/perf/{workload,load}.go "$work/"
suite=frameworks
if [[ ${1:-} == --fiber ]]; then suite=fiber_only; fi
if [[ ${1:-} == --independent || $suite == fiber_only ]]; then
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
cp "$root/scripts/perf/fiber.go.tmpl" "$work/fiber.go"
cp "$root/scripts/perf/$suite.go.tmpl" "$work/frameworks.go"
(
  cd "$work"
  go mod init example.com/compare
  go mod edit -require=shanraq.com@v0.0.0 -replace="shanraq.com=$root"
  pins=(github.com/gofiber/fiber/v3@v3.7.0)
  if [[ $suite == frameworks ]]; then
    pins+=(github.com/gin-gonic/gin@v1.12.0 go.laravel.com@v0.3.0
      github.com/goravel/framework@v1.18.1 github.com/goravel/gin@v1.18.1
      github.com/labstack/echo/v5@v5.5.0 github.com/go-chi/chi/v5@v5.5.0)
    # Goravel imports the pre-1.0 logging API. Use its compatible telemetry
    # family only in the disposable module. No tracing or exporters are enabled.
    for module in '' /metric /trace /sdk /sdk/metric /exporters/otlp/otlptrace /exporters/otlp/otlptrace/otlptracehttp; do
      go mod edit -replace="go.opentelemetry.io/otel$module=go.opentelemetry.io/otel$module@v1.45.0"
    done
    go mod edit -replace=go.opentelemetry.io/otel/log=go.opentelemetry.io/otel/log@v0.20.0
  fi
  for pin in "${pins[@]}"; do go mod edit -require="$pin"; done
  go build -mod=mod -p 2 -ldflags="-s -w" -o compare .
  if [[ ${BENCH_FRAMEWORK:-} != "" ]]; then
    modules="$root/bin/perf/modules.txt"
    if [[ $suite == fiber_only ]]; then modules="$root/bin/perf/fiber-modules.txt"; fi
    go version -m compare > "$modules"
    grep -Fq "$(printf '=>\t%s\t' "$root")" "$modules" || {
      echo "Shanraq was not built from this checkout" >&2
      exit 1
    }
    # Reject silent upgrades of directly compared modules.
    for pin in "${pins[@]}"; do
      grep -Fq "$(printf 'dep\t%s\t%s\t' "${pin%@*}" "${pin#*@}")" "$modules" || {
        echo "Unexpected dependency version for $pin" >&2
        exit 1
      }
    done
  fi
)
"$work/compare" "$@"
