#!/usr/bin/env bash
# Bind a successful local rehearsal to one clean tree. Never create a Git tag.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off
goroot=$(go env GOROOT)
export PATH="$goroot/bin:$PATH" GOTOOLCHAIN=local
receipt=bin/audit/release-freeze.txt

identity() {
  local sha version changes
  sha=$(git rev-parse --verify HEAD)
  changes=$(git status --porcelain --untracked-files=normal)
  if [[ -n "$changes" ]]; then
    echo 'Use a clean checkout for release validation' >&2
    exit 1
  fi
  version=$(git show "$sha:cmd/site/discovery.go" | sed -n 's/^const goVersion = "\(.*\)"$/\1/p')
  if [[ ! "$version" =~ ^v[01]\.[0-9]+\.[0-9]+(-rc\.[1-9][0-9]*)?$ ]] ||
     [[ -n "${RELEASE_VERSION:-}" && "$version" != "$RELEASE_VERSION" ]] ||
     [[ ! -s "docs/releases/$version.md" ]]; then
    echo 'Check the advertised version and its release notes' >&2
    exit 1
  fi
  printf 'version=%s\ncommit=%s\n' "$version" "$sha"
  git show -s --format='tree=%T' "$sha"
  go version
}

case "${1:-}" in
  check)
    mkdir -p bin/audit
    rm -f "$receipt"
    before=$(identity)
    printf '%s\n' "$before"
    make check-security
    make check
    make check-jethttp-allocations
    make fuzz-jethttp
    make check-compat-postgres
    make check-module-install
    make test-postgres-batches
    make test-release
    make test-jethttp-recovery
    make test-jethttp-faults
    make audit
    bash scripts/test-next-rc.sh
    APP_ENV=production HTTP_ALLOWED_HOSTS=shanraq.com go run ./cmd/site -check
    after=$(identity)
    [[ "$before" == "$after" ]] || { echo 'Candidate changed during validation' >&2; exit 1; }
    printf '%s\n' "$after" > "$receipt"
    ;;
  verify)
    current=$(identity)
    if [[ ! -s "$receipt" ]] || ! printf '%s\n' "$current" | cmp -s - "$receipt"; then
      echo 'Missing or stale release validation. Run make check-release-local.' >&2
      exit 1
    fi
    printf '%s\n' "$current"
    ;;
  *) echo 'Expected check or verify' >&2; exit 2 ;;
esac
