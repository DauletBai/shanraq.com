#!/usr/bin/env bash
# Exercise a real versioned go install before the public tag exists.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-install.XXXXXXXX")
trap 'chmod -R u+w "$work"; rm -rf -- "$work"' EXIT
export GOTOOLCHAIN=local GOWORK=off GOMODCACHE="$work/cache" GOBIN="$work/bin"
export GOPROXY="file://$work/proxy" GOSUMDB=off
v=v0.1.0-rc.4
proxy="$work/proxy/shanraq.com/@v"
mkdir -p "$proxy"
echo "$v" > "$proxy/list"
printf '{"Version":"%s","Time":"2026-12-20T00:00:00Z"}\n' "$v" > "$proxy/$v.info"
cp go.mod "$proxy/$v.mod"
# Reproduce Go's module boundary using the same commit as the archive.
# Test tools can add nested modules without changing the installed library.
paths=(.)
git ls-tree -r --name-only -z HEAD > "$work/tree"
while IFS= read -r -d '' name; do
  case "$name" in
    */go.mod) paths+=(":(exclude,literal)${name%/go.mod}") ;;
  esac
done < "$work/tree"
git archive --format=zip --prefix="shanraq.com@$v/" HEAD -- "${paths[@]}" > "$proxy/$v.zip"
cd "$work"
go install "shanraq.com/cmd/shnrq@$v"
export GOPROXY=off
"$GOBIN/shnrq" version -json | grep -F "\"version\":\"$v\""
"$GOBIN/shnrq" new tea --template ecommerce
grep -F "shanraq.com $v" tea/go.mod
if grep -q replace tea/go.mod; then exit 1; fi
test -s tea/migrations/003_merchandising.up.sql
test -s tea/migrations/004_tea_sizes.up.sql
test -s tea/migrations/005_inventory.up.sql
test -s tea/operations.go
test -s tea/rewards.go
test -s tea/migrations/006_rewards.up.sql
test -s tea/merchandising.go
"$GOBIN/shnrq" new shop example.com/shop
cd shop
grep -Fx "require shanraq.com $v" go.mod
if grep -q replace go.mod; then exit 1; fi
test -s go.sum
"$GOBIN/shnrq" resource products name:string
"$GOBIN/shnrq" check
