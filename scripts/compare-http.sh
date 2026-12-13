#!/usr/bin/env bash
# Keep all comparison dependencies outside the framework's module.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-http.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
cp "$root/observe/benchmark_test.go" "$work/benchmark_test.go"
cp "$root/scripts/compare_http_test.go.tmpl" "$work/compare_test.go"
cd "$work"
export GOWORK=off
go mod init example.com/compare
go mod edit -replace="shanraq.com=$root" -require=shanraq.com@v0.0.0 \
  -require=github.com/go-chi/chi/v5@v5.5.0 -require=github.com/labstack/echo/v5@v5.5.0
go version
go test -mod=mod -run '^$' -bench '^BenchmarkCompare$' -benchmem -count=5 "$@"
