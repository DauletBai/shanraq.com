#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/review"
export GOWORK=off
go mod verify
go test -mod=readonly -count=1 -v ./...
for impl in shanraq gin fiber laravel; do
  gofmt "$impl.go" | awk -v name="$impl" '
    /^func / {counting=1}
    counting && NF && $1 !~ /^\/\// {lines++}
    END {if (!lines) exit 1; printf "%-10s %d lines\n",name,lines}'
done
