#!/usr/bin/env bash
# Keep tooling outside all three application modules.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off
goroot=$(go env GOROOT)
export PATH="$goroot/bin:$PATH" GOTOOLCHAIN=local
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
GOBIN="$work" go install golang.org/x/vuln/cmd/govulncheck@v1.11.0
"$work/govulncheck" -version
for dir in . examples/shop/server scripts/apicheck; do
  (
    cd "$dir"
    module=$(go list -m)
    echo "Checking $module"
    go list -mod=readonly -deps -test ./... >/dev/null
    go mod verify
    GOPROXY=off "$work/govulncheck" -test ./...
  )
done
# The root module's ./... does not run the shop's tests.
(cd examples/shop/server && GOPROXY=off go test -mod=readonly -race -count=1 ./...)
