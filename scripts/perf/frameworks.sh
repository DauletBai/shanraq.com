#!/usr/bin/env bash
# Resolve third-party packages only in this disposable module.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-compare.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
export GOWORK=off
cp "$root"/cmd/perf/{main,workload,report,load}.go "$work/"
cp "$root/scripts/perf/frameworks.go.tmpl" "$work/frameworks.go"
(
  cd "$work"
  go mod init example.com/compare
  go mod edit -replace="shanraq.com=$root" -require=shanraq.com@v0.0.0 \
    -require=github.com/gin-gonic/gin@v1.12.0 -require=github.com/gofiber/fiber/v3@v3.7.0 \
    -require=github.com/goravel/framework@v1.18.1 -require=github.com/goravel/gin@v1.18.1 \
    -require=github.com/labstack/echo/v5@v5.5.0 -require=github.com/go-chi/chi/v5@v5.5.0
  go build -mod=mod -p 2 -ldflags="-s -w" -o compare .
)
"$work/compare" "$@"
