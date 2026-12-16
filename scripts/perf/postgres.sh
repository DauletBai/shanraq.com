#!/usr/bin/env bash
# Only the disposable generated application imports the PostgreSQL driver.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d /tmp/shnrq-load.XXXXXXXX)
export LC_ALL=C GOWORK=off PGHOST="$work" PGDATABASE=postgres PGUSER=shanraq_load PGPORT=56433
unset PGSERVICE PGSERVICEFILE PGHOSTADDR PGOPTIONS PGPASSWORD PGPASSFILE
cleanup() {
  if [[ -f "$work/standby/postmaster.pid" ]]; then
    pg_ctl -D "$work/standby" -m fast -w stop || return 1
  fi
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
  go mod edit -require=github.com/jackc/pgx/v5@v5.13.0
  case "${1:-}" in
    --failover)
      mkdir -p internal/cluster
      cp "$root/scripts/postgres_failover_test.go.tmpl" internal/cluster/failover_test.go
      go test -race -mod=mod -c -o "$work/failover.test" ./internal/cluster
      ;;
    --scale)
      mkdir -p cmd/scale "$root/bin/perf"
      cp "$root/scripts/perf/highload.go.tmpl" cmd/scale/main.go
      go build -mod=mod -o "$work/scale" ./cmd/scale
      ;;
    --distributed)
      mkdir -p internal/cluster "$root/bin/audit"
      cp "$root/scripts/distributed_test.go.tmpl" internal/cluster/distributed_test.go
      go test -race -coverpkg=shanraq.com/distributed -mod=mod -c -o "$work/cluster.test" ./internal/cluster
      ;;
    --test|--bench)
      cp "$root/scripts/perf/postgres_test.go.tmpl" internal/products/postgres_test.go
      if [[ $1 == --test ]]; then
        mkdir -p "$root/bin/audit"
        cp "$root/scripts/perf/services_test.go.tmpl" internal/products/services_test.go
        go test -coverpkg=shanraq.com/queue -mod=mod -c -o "$work/repository.test" ./internal/products
      else
        go test -mod=mod -c -o "$work/repository.test" ./internal/products
      fi
      ;;
    *)
      mkdir -p cmd/perf
      cp "$root"/cmd/perf/{main,workload,report,load}.go cmd/perf/
      cp "$root/scripts/perf/postgres.go.tmpl" cmd/perf/postgres.go
      go build -mod=mod -o "$work/load" ./cmd/perf
      ;;
  esac
)
initdb -U "$PGUSER" -A trust --no-locale -E UTF8 -D "$work/db" > "$work/init.log"
pg_ctl -D "$work/db" -l "$work/server.log" -o "-c listen_addresses='' -k $work -p $PGPORT" -w start
psql -X -q -v ON_ERROR_STOP=1 -f "$work/migrate.sql"
if [[ ${1:-} == --failover ]]; then
  (cd "$work" && ./failover.test -test.v -test.timeout=90s)
  exit 0
fi
if [[ ${1:-} == --distributed ]]; then
  unset SHANRAQ_TEST_WORKER SHANRAQ_AFTER_RESTART
  "$work/cluster.test" -test.v -test.timeout=90s -test.coverprofile="$root/bin/audit/distributed-postgres.out"
  pg_ctl -D "$work/db" -l "$work/server.log" -m fast -w restart
  SHANRAQ_AFTER_RESTART=1 "$work/cluster.test" -test.v -test.run='^TestDatabaseRestart$' -test.timeout=30s
  exit 0
fi
psql -X -q -v ON_ERROR_STOP=1 <<'SQL'
INSERT INTO products(name,price_tiyn,active)
SELECT 'Tea ' || id, id*100, true FROM generate_series(1,10000) AS id;
ANALYZE products;
SELECT version();
SQL
case "${1:-}" in
  --scale)
    PG_VERSION=$(psql -X -At -v ON_ERROR_STOP=1 -c "SHOW server_version")
    export PG_VERSION
    "$work/scale" "$root/bin/perf/postgres-scale.json"
    ;;
  --test) "$work/repository.test" -test.v -test.coverprofile="$root/bin/audit/queue-postgres.out" ;;
  --bench) "$work/repository.test" -test.v -test.bench=. -test.benchmem -test.benchtime=300ms -test.count=5 ;;
  *) "$work/load" "$@" ;;
esac
