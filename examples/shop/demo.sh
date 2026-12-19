#!/usr/bin/env bash
# Dedicated Unix socket and temporary database. Never use the developer's PG service.
set -euo pipefail
cd "$(dirname "$0")"
for tool in go initdb pg_ctl psql; do
  command -v "$tool" >/dev/null || { echo "Missing $tool. See README.md for setup." >&2; exit 1; }
done
work=$(mktemp -d /tmp/shanraq-shop.XXXXXXXX)
cleanup() {
  if [[ -f "$work/db/postmaster.pid" ]]; then
    pg_ctl -D "$work/db" -m fast -w stop || return 1
  fi
  rm -rf -- "$work"
}
trap cleanup EXIT
unset PGHOSTADDR PGSERVICE PGSERVICEFILE PGPASSWORD PGPASSFILE PGOPTIONS PGSSLMODE
export PGHOST="$work" PGUSER=shop PGDATABASE=postgres PGPORT=56344 LC_ALL=C GOWORK=off
export SHOP_DATABASE_URL="host=$work port=$PGPORT user=shop dbname=postgres sslmode=disable"
initdb -U shop -A trust --no-locale -E UTF8 -D "$work/db" >/dev/null
pg_ctl -D "$work/db" -l "$work/log" -o "-c listen_addresses='' -k $work -p $PGPORT" -w start
go build -o "$work/shop" .
if [[ ${1:-serve} == test ]]; then
  go vet ./...
  "$work/shop" -init
  SHOP_TEST_DSN="$SHOP_DATABASE_URL" go test -count=1 -race ./...
  pg_ctl -D "$work/db" -l "$work/log" -m fast -w restart
  "$work/shop" -init
  [[ $(psql -XAtc "SELECT count(*), sum(total_cents) FROM orders WHERE customer IS NULL") == '12|17300' ]]
  echo 'Checkout, replay, rollback and database restart passed.'
else
  "$work/shop" -create-admin manager
  "$work/shop"
fi
