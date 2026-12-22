#!/usr/bin/env bash
# Resolve third-party packages only in this disposable module.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-compare.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
export GOWORK=off
cp "$root"/cmd/perf/{workload,load}.go "$work/"
suite=frameworks
module=example.com/compare
flags=(-mod=mod)
pipeline=false
docker_suite=false
if [[ ${1:-} == --docker ]]; then
  docker_suite=true
  source "$root/scripts/perf/docker.sh"
  docker_prepare
  set -- --native "${@:2}"
fi
if [[ ${1:-} == --fiber ]]; then suite=fiber_only; fi
check_only=false
if [[ ${1:-} == --native-check ]]; then check_only=true; fi
native_pipeline=false
if [[ ${1:-} == --native-pipeline ]]; then native_pipeline=true; fi
if [[ ${1:-} == --native || $native_pipeline == true || $check_only == true ]]; then
  suite=native
  module=shanraq.com/compare
  flags+=(-tags=shanraq_perf)
  unset BENCH_MIXED
fi
if [[ ${1:-} == --public ]]; then suite=public; fi
if [[ ${1:-} == --pipeline ]]; then suite=public; pipeline=true; fi
if [[ ${1:-} == --independent || $suite != frameworks ]]; then
  shift
  if $docker_suite; then
    cp "$root/scripts/perf/docker.go.tmpl" "$work/main.go"
    mkdir "$work/rate"
    cp "$root/scripts/perf/rate/"{schedule,validator,jitter}.go "$work/rate/"
    cp "$root/scripts/perf/rate.go.tmpl" "$work/rate.go"
    cp "$root/scripts/perf/trace.go.tmpl" "$work/trace.go"
    cp "$root/scripts/perf/fasthttp.go.tmpl" "$work/fast.go"
  else
    cp "$root/scripts/perf/independent.go.tmpl" "$work/main.go"
  fi
  cp "$root/scripts/perf/items.go.tmpl" "$work/items.go"
  BENCH_REVISION=$(git -C "$root" rev-parse HEAD)
  if [[ -n $(git -C "$root" status --porcelain) ]]; then
    if [[ $suite != public && $suite != native && ! ( $suite == fiber_only && ${1:-} == -cold ) ]]; then
      echo "Commit local changes before recording a reproducible comparison." >&2
      exit 1
    fi
    BENCH_REVISION="${BENCH_REVISION}-dirty"
  fi
  export GOMAXPROCS=2
  export BENCH_REVISION BENCH_FRAMEWORK="$BENCH_REVISION"
  export BENCH_CPU=$(awk -F ': ' '/^model name/{print $2;exit}' /proc/cpuinfo 2>/dev/null || sysctl -n machdep.cpu.brand_string)
else
  cp "$root"/cmd/perf/{main,report}.go "$work/"
fi
cp "$root/scripts/perf/fiber.go.tmpl" "$work/fiber.go"
if [[ $suite == frameworks || $suite == native ]]; then
  cp "$root/scripts/perf/frameworks.go.tmpl" "$work/routers.go"
fi
if [[ $suite == frameworks ]]; then
  cp "$root/scripts/perf/legacy.go.tmpl" "$work/frameworks.go"
else
  cp "$root/scripts/perf/$suite.go.tmpl" "$work/frameworks.go"
fi
(
  cd "$work"
  go mod init "$module"
  go mod edit -require=shanraq.com@v0.0.0 -replace="shanraq.com=$root"
  pins=(github.com/gofiber/fiber/v3@v3.7.0)
  if [[ $suite == frameworks || $suite == native ]]; then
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
  if $docker_suite; then
    pins+=(github.com/valyala/fasthttp@v1.78.0)
    export GOOS=linux GOARCH="$docker_arch" CGO_ENABLED=0
  fi
  for pin in "${pins[@]}"; do go mod edit -require="$pin"; done
  go build "${flags[@]}" -p 2 -ldflags="-s -w" -o compare .
  if [[ ${BENCH_FRAMEWORK:-} != "" ]]; then
    modules="$root/bin/perf/modules.txt"
    if [[ $suite == fiber_only ]]; then modules="$root/bin/perf/fiber-modules.txt"; fi
    if [[ $suite == native ]]; then modules="$work/matched-modules.txt"; fi
    if [[ $suite == public ]]; then modules="$root/bin/perf/public-modules.txt"; fi
    if [[ ${pipeline:-} == true ]]; then modules="$root/bin/perf/pipeline-modules.txt"; fi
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
if $docker_suite; then
  docker_compare "$@"
  exit 0
fi
if [[ ${pipeline:-} == true ]]; then
  cp "$root/cmd/perf/pipeline_test.go" "$work/"
  cp "$root/scripts/perf/pipeline_test.go.tmpl" "$work/fiber_test.go"
  (
    cd "$work"
    go test -c -o pipeline.test .
    for round in 0 1 2 3 4 5; do
      PIPELINE_ROUND=$round ./pipeline.test -test.run '^$' -test.bench '^BenchmarkPipelineTCP$' -test.cpu=4 -test.benchtime=65536x
    done
  )
  exit 0
fi
if [[ $suite == public ]]; then
  # Use the same alternating requests and response checks in both processes.
  sed 's/^package readhttp$/package main/' "$root/readhttp/replay_conn_test.go" > "$work/conn_test.go"
  cp "$root/scripts/perf/public_test.go.tmpl" "$work/replay_test.go"
  replay=(-run '^$' -benchmem -benchtime=350ms -count=5)
  (
    unset GOMAXPROCS
    go test "${replay[@]}" -bench '^BenchmarkRequestLifecycle$/^JSON$' ./readhttp
    go test "${replay[@]}" -bench '^BenchmarkPublicLifecycle$' ./readhttp
    cd "$work"
    go test "${replay[@]}" -bench '^BenchmarkFiberReplay$' .
  )
fi
if [[ $suite == native ]]; then
  cp "$root/scripts/perf/native_test.go.tmpl" "$work/native_test.go"
  (
    cd "$work"
    for mode in basic monitored; do
      echo "Checking matched profile $mode"
      BENCH_NATIVE_PROFILE=$mode go test "${flags[@]}" -count=1 .
    done
  )
  if [[ $check_only == true ]]; then exit 0; fi
  power_source=
  check_power() {
    if command -v pmset >/dev/null 2>&1; then
      local source
      source=$(pmset -g batt | sed -n '1p')
      echo "$source"
      case "$source" in
        *"AC Power"*) ;;
        *"Battery Power"*)
          if [[ ${BENCH_ALLOW_BATTERY:-0} != 1 ]]; then
            echo "Use AC power or explicitly set BENCH_ALLOW_BATTERY=1." >&2
            exit 1
          fi ;;
        *) echo "Unknown power source." >&2; exit 1 ;;
      esac
      if [[ -n $power_source && $source != "$power_source" ]]; then
        echo "Power source changed during the comparison." >&2
        exit 1
      fi
      power_source=$source
      pmset -g | awk '$1 == "lowpowermode" {enabled = $2} END {exit (enabled != "0")}' || {
        echo "Disable Low Power Mode before recording a comparison." >&2
        exit 1
      }
    fi
  }
  check_power
  if [[ $native_pipeline == true ]]; then
    cp "$root/cmd/perf/pipeline_test.go" "$work/"
    cp "$root/scripts/perf/native_pipeline_test.go.tmpl" "$work/matched_pipeline_test.go"
    cd "$work"
    go test "${flags[@]}" -p 2 -c -o matched.test .
    export BENCH_NATIVE_PROFILE=monitored
    for round in {0..9}; do
      check_power
      PIPELINE_ROUND=$round ./matched.test -test.run '^$' -test.bench '^BenchmarkMatchedPipeline$' -test.cpu=4 -test.benchtime=65536x
    done
    check_power
    exit 0
  fi
  for mode in basic monitored; do
    BENCH_NATIVE_PROFILE=$mode "$work/compare" -scale "$work/matched-$mode.json"
    check_power
  done
  mv "$work"/matched-{basic.json,monitored.json,modules.txt} "$root/bin/perf/"
  exit 0
fi
"$work/compare" "$@"
