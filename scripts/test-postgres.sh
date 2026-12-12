#!/usr/bin/env bash
# Run from the checkout after make build. Requires local PostgreSQL tools.
set -euo pipefail
root=$PWD
work=$(mktemp -d /tmp/shnrq-pg.XXXXXXXX)
export LC_ALL=C PGHOST="$work" PGDATABASE=postgres PGUSER=shanraq_test PGPORT=56432
unset PGSERVICE PGHOSTADDR PGOPTIONS
cleanup() {
  if [[ -f "$work/db/postmaster.pid" ]]; then
    pg_ctl -D "$work/db" -m fast -w stop || return 1
  fi
  rm -rf -- "$work"
}
trap cleanup EXIT
initdb -U "$PGUSER" -A trust --no-locale -E UTF8 -D "$work/db" > "$work/init.log"
pg_ctl -D "$work/db" -l "$work/server.log" -o "-c listen_addresses='' -k $work -p $PGPORT" -w start
sql() { psql -X -qAt -v ON_ERROR_STOP=1 "$@"; }
shnrq() { "$root/bin/shnrq" "$@"; }
shnrq new "$work/app" example.com/integration
cd "$work/app"
shnrq resource products name:string price_tiyn:int64 active:bool
for iteration in 1 2; do
  shnrq migrate | sql
  shnrq seed | sql
done
[[ $(sql -c "SELECT count(*) FROM products") == 1 ]]
echo "INSERT INTO products VALUES (DEFAULT,'Second',2,true);" > seeds/first.sql
echo '-- changed' >> seeds/products.sql
if shnrq seed | sql 2>"$work/drift.log"; then exit 1; fi
grep -q 'Modified file' "$work/drift.log"
[[ $(sql -c "SELECT count(*) FROM products") == 1 ]]

statements() {
  for name in enqueue claim finish; do
    echo "PREPARE $name AS"
    cat "$root/queue/sql/$name.sql"
    echo ';'
  done
}
run() { { statements; echo "$1"; } | sql; }
run "EXECUTE enqueue('mail','{}','slot1',now(),2); EXECUTE enqueue('mail','{}','slot1',now(),2);"
[[ $(sql -c "SELECT count(*) FROM shanraq.jobs") == 1 ]]
run "EXECUTE claim(30000,'[\"mail\"]');" > "$work/a" &
a=$!
run "EXECUTE claim(30000,'[\"mail\"]');" > "$work/b" &
b=$!
wait "$a"
wait "$b"
[[ "$(cat "$work/a" "$work/b")" == '1|mail|{}|1' ]]
sql -c "UPDATE shanraq.jobs SET available_at=now()-interval '1 second'"
[[ $(run "EXECUTE claim(30000,'[\"mail\"]');") == '1|mail|{}|2' ]]
run "EXECUTE finish(1,1,true,0);"
[[ $(sql -c "SELECT state FROM shanraq.jobs") == running ]]
run "EXECUTE finish(1,2,false,0);"
[[ $(sql -c "SELECT state FROM shanraq.jobs") == failed ]]
run "EXECUTE enqueue('report','{}','slot2',now(),2);"
[[ $(run "EXECUTE claim(30000,'[\"report\"]');") == *'|report|{}|1' ]]
run "EXECUTE finish(3,1,false,0);"
[[ $(run "EXECUTE claim(30000,'[\"report\"]');") == *'|report|{}|2' ]]
run "EXECUTE finish(3,2,true,0);"
[[ $(sql -c "SELECT state FROM shanraq.jobs WHERE kind='report'") == done ]]
# A worker must skip older jobs of other kinds without consuming an attempt.
run "EXECUTE enqueue('mail','{}','mail-only',now()-interval '1 minute',1);
     EXECUTE enqueue('report','{}','report-only',now(),1);"
[[ $(run "EXECUTE claim(30000,'[\"export\",\"report\"]');") == *'|report|{}|1' ]]
[[ -z $(run "EXECUTE claim(30000,'[\"report\"]');") ]]
[[ $(sql -c "SELECT state,attempts FROM shanraq.jobs WHERE dedup_key='mail-only'") == 'ready|0' ]]
[[ $(run "EXECUTE claim(30000,'[\"mail\"]');") == *'|mail|{}|1' ]]

# Only the matching worker may retire an expired final attempt.
sql -c "UPDATE shanraq.jobs SET available_at=now()-interval '1 second' WHERE dedup_key='mail-only'"
run "EXECUTE claim(30000,'[\"report\"]');"
[[ $(sql -c "SELECT state FROM shanraq.jobs WHERE dedup_key='mail-only'") == running ]]
run "EXECUTE claim(30000,'[\"mail\"]');"
[[ $(sql -c "SELECT state FROM shanraq.jobs WHERE dedup_key='mail-only'") == failed ]]
echo 'PostgreSQL migration, rollback, seed, routing, lease, retry and concurrency checks passed.'
