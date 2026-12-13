#!/usr/bin/env bash
# Only the disposable generated application imports the PostgreSQL driver.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d /tmp/shnrq-load.XXXXXXXX)
export LC_ALL=C GOWORK=off PGHOST="$work" PGDATABASE=postgres PGUSER=shanraq_load PGPORT=56433
unset PGSERVICE PGSERVICEFILE PGHOSTADDR PGOPTIONS PGPASSWORD PGPASSFILE
cleanup() {
  if [[ -f "$work/db/postmaster.pid" ]]; then
    pg_ctl -D "$work/db" -m fast -w stop || return 1
  fi
  rm -rf -- "$work"
}
trap cleanup EXIT
"$root/bin/shnrq" new -local "$root" "$work/app" example.com/load
(
  cd "$work/app"
  "$root/bin/shnrq" resource products name:string price_tiyn:int64 active:bool
  "$root/bin/shnrq" migrate > "$work/migrate.sql"
  mkdir -p cmd/perf
  cp "$root"/cmd/perf/{main,workload,report,load}.go cmd/perf/
  cp "$root/scripts/perf/postgres.go.tmpl" cmd/perf/postgres.go
  go mod edit -require=github.com/jackc/pgx/v5@v5.13.0
  go build -mod=mod -o "$work/load" ./cmd/perf
)
initdb -U "$PGUSER" -A trust --no-locale -E UTF8 -D "$work/db" > "$work/init.log"
pg_ctl -D "$work/db" -l "$work/server.log" -o "-c listen_addresses='' -k $work -p $PGPORT" -w start
psql -X -q -v ON_ERROR_STOP=1 -f "$work/migrate.sql"
psql -X -q -v ON_ERROR_STOP=1 <<'SQL'
INSERT INTO products(name,price_tiyn,active)
SELECT 'Tea ' || id, id*100, true FROM generate_series(1,10000) AS id;
ANALYZE products;
SELECT version();
SQL
"$work/load" "$@"
