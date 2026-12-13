#!/usr/bin/env bash
# Exercise the same offline kit that a developer unpacks on a clean machine.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-release.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off APP_ENV=development
unset RELEASE_VERSION GOROOT
commit=$(git rev-parse HEAD)
version=dev-${commit:0:12}
for pass in first second; do
  go run ./internal/release -host -out "$work/$pass"
done
kit="$work/first/$version"
cmp "$kit/SHA256SUMS" "$work/second/$version/SHA256SUMS"
(
  cd "$kit"
  if command -v sha256sum >/dev/null; then
    sha256sum --check SHA256SUMS
  else
    shasum -a 256 -c SHA256SUMS
  fi
  unzip -q ./*.zip -d "$work/unpacked"
)
cmp LICENSE "$work/unpacked/shanraq/LICENSE"
cd "$work/unpacked/shanraq"
cli="$PWD/bin/shnrq"
"$cli" version -json > "$work/version"
grep -Fq "\"version\":\"$version\"" "$work/version"
grep -Fq "\"revision\":\"$commit\"" "$work/version"
"$cli" new ../shop example.com/shop
cd ../shop
"$cli" resource products name:string
"$cli" check
echo "Reproducible kit and offline starter passed."
