#!/usr/bin/env bash
# Run from a checkout with release tags. Never edit an app or switch branches.
set -euo pipefail
cd "$(dirname "$0")/.."
root=$PWD
work=$(mktemp -d /tmp/shnrq-compat.XXXXXXXX)
cleanup() {
  if [[ -f "$work/db/postmaster.pid" ]]; then
    pg_ctl -D "$work/db" -m fast -w stop || return 1
  fi
  rm -rf -- "$work"
}
trap cleanup EXIT
export GOWORK=off
# Use the same toolchain in the disposable apps as in the framework.
export PATH="$(go env GOROOT)/bin:$PATH"
export GOTOOLCHAIN=local

# RC8 is the first release using Jet Templates throughout. Check the most
# recent prior RC too, so an addition in a later RC cannot vanish unnoticed.
tags=$(git tag --merged HEAD --list 'v0.1.0-rc.*' --sort=-version:refname)
bases=(v0.1.0-rc.8)
head=$(git rev-parse HEAD)
while read -r tag; do
  [[ "$tag" =~ ^v0\.1\.0-rc\.([1-9][0-9]*)$ ]] || continue
  if (( BASH_REMATCH[1] <= 8 )); then break; fi
  bases+=("$tag")
  # A rerun after tagging must still compare with the preceding release.
  if [[ $(git rev-parse "$tag^{commit}") != "$head" ]]; then break; fi
done <<< "$tags"
if ! grep -qxF v0.1.0-rc.8 <<< "$tags" || ! grep -qxF v0.1.0-rc.7 <<< "$tags"; then
  echo 'Missing RC history. Use a full checkout with release tags.' >&2
  exit 1
fi

(
  cd scripts/apicheck
  go test -mod=readonly ./...
  go build -mod=readonly -o "$work/apicheck" .
)
export GOPROXY=off
go build -o "$work/current" ./cmd/shnrq
archive() {
  mkdir "$work/$1"
  git archive "refs/tags/$1" | tar -xf - -C "$work/$1"
}
for base in "${bases[@]}"; do
  archive "$base"
  echo "Checking exports against $base"
  "$work/apicheck" "$work/$base" "$root"
done

if [[ ${SHANRAQ_COMPAT_POSTGRES:-0} == 1 ]]; then
  export PGHOST="$work" PGPORT=56432 PGUSER=compat_test PGDATABASE=postgres LC_ALL=C
  unset PGSERVICE PGSERVICEFILE PGHOSTADDR PGOPTIONS
  initdb -U "$PGUSER" -A trust --no-locale -E UTF8 -D "$work/db" > "$work/init.log"
  pg_ctl -D "$work/db" -l "$work/server.log" -o "-c listen_addresses='' -k $work -p $PGPORT" -w start
fi

sql() { psql -X -qAt -v ON_ERROR_STOP=1 "$@"; }

upgrade_database() {
  local db="upgrade_${base##*.}"
  sql -c "CREATE DATABASE $db"
  export PGDATABASE=$db
  "$work/old" migrate | sql
  sql -c "INSERT INTO books(title) VALUES ('original')"
  "$cli" migrate | sql
  "$cli" evolve books title:string 'note:string?'
  for pass in 1 2; do "$cli" migrate | sql; done
  [[ $(sql -c "SELECT id,title,note IS NULL FROM books") == '1|original|t' ]]
  [[ $(sql -c "INSERT INTO books(title,note) VALUES ('new','verified') RETURNING id") == 2 ]]
  go test -count=1 ./...
  echo "PostgreSQL upgrade preserved the row, identity and nullable column"
}

# The README starter commands are run against released CLI sources. Only
# the module replacement changes during an upgrade. Never regenerate the app.
upgrade() (
  local base=$1 target=$2 cli=$3 kind=$4
  local app="$work/$base-$kind"
  echo "Testing $base $kind starter against $target"
  if [[ "$kind" == api ]]; then
    "$work/old" new -local "$work/$base" "$app" example.org/library --template api
  else
    "$work/old" new -local "$work/$base" "$app" example.org/library
  fi
  cd "$app"
  if [[ "$kind" == website ]]; then "$work/old" page about; fi
  "$work/old" resource books title:string
  go test -count=1 ./...
  "$work/old" openapi > before.json
  go mod edit -replace="shanraq.com=$target"
  go test -count=1 ./...
  "$cli" openapi > after.json
  if [[ "$kind" == api ]]; then
    go build -o "$app/server" .
    python3 -B "$root/scripts/testdata/check-api.py" before.json after.json ./server
    if [[ ${SHANRAQ_COMPAT_POSTGRES:-0} == 1 ]]; then upgrade_database; fi
  else
    python3 -B "$root/scripts/testdata/check-api.py" before.json after.json
  fi
)

archive v0.1.0-rc.7
for base in v0.1.0-rc.7 "${bases[@]}"; do
  (cd "$work/$base" && go build -o "$work/old" ./cmd/shnrq)
  target=$root
  cli=$work/current
  if [[ "$base" == v0.1.0-rc.7 ]]; then
    target="$work/v0.1.0-rc.8"
    cli="$work/rc8"
    (cd "$target" && go build -o "$cli" ./cmd/shnrq)
  fi
  for kind in website api; do upgrade "$base" "$target" "$cli" "$kind"; done
done

# Compare newly generated contracts for identical input as well as existing apps.
plan="$work/v0.1.0-rc.8/examples/orders/blueprint.json"
for build in rc8 current; do
  if [[ "$build" == rc8 ]]; then source_dir="$work/v0.1.0-rc.8"; else source_dir="$root"; fi
  "$work/$build" compose -check "$plan"
  "$work/$build" compose -local "$source_dir" "$plan" "$work/sales-$build"
  (cd "$work/sales-$build" && "$work/$build" openapi > "$work/$build.json")
done
python3 -B "$root/scripts/testdata/check-api.py" "$work/rc8.json" "$work/current.json" --sales
