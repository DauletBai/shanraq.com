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
start_cluster() {
  pg_ctl -D "$work/db" -l "$work/server.log" -o "-c listen_addresses='' -k $work -p $PGPORT" -w start
}
start_cluster
sql() { psql -X -qAt -v ON_ERROR_STOP=1 "$@"; }
shnrq() { "$root/bin/shnrq" "$@"; }
shnrq new -local "$root" "$work/app" example.com/integration --template api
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

# Runtime packages are independent from the starter's application migrations.
for migration in "$root"/postgres/migrations/*.up.sql; do
  sql -f "$migration"
done
# Exercise the exact statements embedded by auth.NewPostgresStore.
session_sql() {
  {
    for name in create start resume inspect replace revoke_subject consume devices disconnect; do
      echo "PREPARE session_$name AS"
      cat "$root/auth/sql/$name.sql"
      echo ';'
    done
    echo "$1"
  } | sql
}
session_sql "EXECUTE session_create('sam','test','[\"member\"]')"
session_sql "EXECUTE session_create('sam','duplicate','[]')"
[[ $(sql -c "SELECT password_hash FROM shanraq.accounts WHERE username='sam'") == test ]]
first="decode(repeat('01',32),'hex')"
second="decode(repeat('02',32),'hex')"
[[ $(session_sql "EXECUTE session_start($first,'sam',1,now()+interval '1 hour',now()+interval '5 minutes',NULL,'Browser',now())") == sam ]]
idle=$(sql -c "SELECT idle_until FROM shanraq.sessions WHERE digest=$first")
[[ $(session_sql "EXECUTE session_inspect($first,now())") == 'sam|["member"]|[]|1' ]]
[[ $(sql -c "SELECT idle_until FROM shanraq.sessions WHERE digest=$first") == "$idle" ]]
[[ -z $(session_sql "EXECUTE session_inspect($first,now()+interval '6 minutes')") ]]
[[ $(session_sql "EXECUTE session_resume($first,now(),now()+interval '20 minutes')") == 'sam|["member"]|[]|1' ]]
[[ $(session_sql "EXECUTE session_start($second,'sam',1,now()+interval '1 hour',now()+interval '5 minutes',$first,'Browser',now())") == sam ]]
[[ $(sql -c "SELECT count(*) FROM shanraq.sessions WHERE digest=$first") == 0 ]]
[[ -z $(session_sql "EXECUTE session_inspect($first,now())") ]]
[[ $(session_sql "EXECUTE session_replace('sam',1,'updated','[\"editor\"]','[\"read\"]',false,'sam@example.test','sealed','digest',100)") == sam ]]
[[ $(sql -c "SELECT count(*) FROM shanraq.sessions") == 0 ]]
session_sql "EXECUTE session_start($first,'sam',1,now()+interval '1 hour',now()+interval '5 minutes',NULL,'Browser',now())"
[[ $(sql -c "SELECT count(*) FROM shanraq.sessions") == 0 ]]
[[ $(session_sql "EXECUTE session_start($second,'sam',2,now()+interval '1 hour',now()+interval '5 minutes',NULL,'Browser',now())") == sam ]]
[[ $(session_sql "EXECUTE session_resume($second,now(),now()+interval '2 hours')") == 'sam|["editor"]|["read"]|2' ]]
[[ $(sql -c "SELECT idle_until=expires_at FROM shanraq.sessions") == t ]]
[[ $(session_sql "EXECUTE session_consume('sam',2,101)") == sam ]]
[[ -z $(session_sql "EXECUTE session_consume('sam',2,101)") ]]
[[ -z $(session_sql "EXECUTE session_consume('sam',1,102)") ]]
device=$(sql -c "SELECT device_id FROM shanraq.sessions WHERE digest=$second")
[[ $(session_sql "EXECUTE session_devices('sam',$second,now())") == "$device|Browser|"*"|t" ]]
[[ -z $(session_sql "EXECUTE session_disconnect('other','$device',$first)") ]]
[[ -z $(session_sql "EXECUTE session_disconnect('sam','$device',$second)") ]]
session_sql "EXECUTE session_replace('sam',1,'stale','[]','[]',true,'sam@example.test','sealed','digest',100)"
[[ $(sql -c "SELECT revision FROM shanraq.accounts WHERE username='sam'") == 2 ]]
expired=$(session_sql "EXECUTE session_resume($second,now()+interval '2 hours',now()+interval '3 hours')")
[[ -z $expired ]]
[[ $(session_sql "EXECUTE session_disconnect('sam','$device',$first)") == sam ]]
sql -c "INSERT INTO shanraq.account_events(username,action,occurred_at) VALUES ('sam','device_revoked',now())"
[[ $(sql -c "SELECT action FROM shanraq.account_events WHERE username='sam' ORDER BY id DESC LIMIT 50") == device_revoked ]]
[[ $(session_sql "EXECUTE session_replace('sam',2,'updated','[]','[]',true,'sam@example.test','sealed','digest',100)") == sam ]]
[[ $(sql -c "SELECT totp_step FROM shanraq.accounts WHERE username='sam'") == 101 ]]
session_sql "EXECUTE session_start($first,'sam',3,now()+interval '1 hour',now()+interval '5 minutes',NULL,'Browser',now())"
[[ $(sql -c "SELECT count(*) FROM shanraq.sessions") == 0 ]]
sql -c "INSERT INTO shanraq.tokens(digest,subject,permissions,expires_at)
        SELECT decode(lpad(n::text,64,'0'),'hex'),owner,'[]',now()+interval '1 hour'
        FROM (VALUES (1,'sam'),(2,'sam'),(3,'other')) AS inputs(n,owner)"
session_sql "EXECUTE session_revoke_subject('sam')"
[[ $(sql -c "SELECT subject FROM shanraq.tokens") == other ]]
echo 'PostgreSQL session rotation, access changes, expiry and revocation checks passed.'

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

# The same delivery must preserve read state and never cross account boundaries.
notice_sql() {
  {
    for name in put list read sent; do
      echo "PREPARE notice_$name AS"
      cat "$root/notification/sql/$name.sql"
      echo ';'
    done
    echo "$1"
  } | sql
}
sql -c "INSERT INTO shanraq.accounts(username,password_hash) VALUES ('reader','test'),('other','test')"
run "BEGIN; EXECUTE enqueue('shanraq.notification','{}','notice:rollback',now(),3); ROLLBACK;"
[[ $(sql -c "SELECT count(*) FROM shanraq.jobs WHERE dedup_key='notice:rollback'") == 0 ]]
run "EXECUTE enqueue('shanraq.notification','{}','notice:report',now(),3);
     EXECUTE enqueue('shanraq.notification','{}','notice:report',now(),3);"
job=$(sql -c "SELECT id FROM shanraq.jobs WHERE dedup_key='notice:report'")
[[ $(run "EXECUTE claim(30000,'[\"shanraq.notification\"]');") == "$job|shanraq.notification|{}|1" ]]
put="EXECUTE notice_put('reader','event:report','Ready','View your report')"
[[ $(notice_sql "$put") == t ]]
item=$(sql -c "SELECT id FROM shanraq.notifications WHERE username='reader'")
[[ -z $(notice_sql "EXECUTE notice_list('other',0)") ]]
notice_sql "EXECUTE notice_read('other',$item)"
[[ $(sql -c "SELECT read_at IS NULL FROM shanraq.notifications WHERE id=$item") == t ]]
notice_sql "EXECUTE notice_read('reader',$item)"
run "EXECUTE finish($job,1,false,0);"
[[ $(run "EXECUTE claim(30000,'[\"shanraq.notification\"]');") == "$job|shanraq.notification|{}|2" ]]
[[ $(notice_sql "$put") == t ]]
notice_sql "EXECUTE notice_sent('reader','event:report')"
[[ $(notice_sql "$put") == f ]]
[[ $(sql -c "SELECT count(*),count(read_at) FROM shanraq.notifications WHERE username='reader'") == '1|1' ]]
[[ $(notice_sql "EXECUTE notice_list('reader',0)") == "$item|Ready|View your report|"* ]]
[[ -z $(notice_sql "EXECUTE notice_list('reader',$item)") ]]
run "EXECUTE finish($job,2,true,0);"
echo 'PostgreSQL notification rollback, retry, deduplication and private inbox checks passed.'

# Exercise the statements embedded by storage.NewPostgresCatalog.
file_sql() {
  {
    for name in add find list drop; do
      echo "PREPARE file_$name AS"
      cat "$root/storage/sql/$name.sql"
      echo ';'
    done
    echo "$1"
  } | sql
}
file_id=0123456789abcdef0123456789abcdef
file_sql "EXECUTE file_add('$file_id','reader','notes.txt','text/plain',8,false,0,0,now())"
[[ $(file_sql "EXECUTE file_find('$file_id')") == "1|$file_id|reader|notes.txt|text/plain|8|f|0|0|"* ]]
[[ -z $(file_sql "EXECUTE file_list('other',0)") ]]
file_sql "EXECUTE file_drop('other','$file_id')"
[[ $(file_sql "EXECUTE file_list('reader',0)") == "1|$file_id|"* ]]
[[ -z $(file_sql "EXECUTE file_list('reader',1)") ]]
file_sql "EXECUTE file_drop('reader','$file_id')"
[[ -z $(file_sql "EXECUTE file_find('$file_id')") ]]
echo 'PostgreSQL file catalog ownership, pagination and deletion checks passed.'

# Use fresh connections to check persistence and the exact embedded cache SQL.
cache_sql() {
  {
    for name in get put remove invalidate prune; do
      echo "PREPARE cache_$name AS"
      cat "$root/cache/sql/$name.sql"
      echo ';'
    done
    echo "$1"
  } | sql
}
cache_sql "EXECUTE cache_put('a','first','[\"old\"]',60000000);
           EXECUTE cache_put('a','second','[\"shop\",\"tea\"]',60000000);
           EXECUTE cache_put('b','other','[\"other\"]',60000000);
           EXECUTE cache_put('c','untagged','[]',60000000);
           EXECUTE cache_invalidate('[\"old\"]');"
[[ $(cache_sql "EXECUTE cache_get('a')") == '\x7365636f6e64' ]]
cache_sql "EXECUTE cache_invalidate('[\"tea\",\"other\"]');"
[[ -z $(cache_sql "EXECUTE cache_get('a'); EXECUTE cache_get('b');") ]]
[[ $(cache_sql "EXECUTE cache_get('c')") == '\x756e746167676564' ]]
cache_sql "EXECUTE cache_put('d','expired','[]',1);"
[[ -z $(cache_sql "EXECUTE cache_get('d')") ]]
[[ $(sql -c "SELECT count(*) FROM shanraq.cache_entries") == 2 ]]
cache_sql "EXECUTE cache_prune;"
[[ $(sql -c "SELECT key FROM shanraq.cache_entries") == c ]]
cache_sql "EXECUTE cache_remove('c');"
[[ $(sql -c "SELECT count(*) FROM shanraq.cache_entries") == 0 ]]
echo 'PostgreSQL cache persistence, replacement, tags, expiry and cleanup checks passed.'

# Independent clients must share a single burst even on the first insert.
limit_sql() {
  {
    for name in take prune; do
      echo "PREPARE limit_$name AS"
      cat "$root/ratelimit/sql/$name.sql"
      echo ';'
    done
    echo "$1"
  } | sql
}
bucket="decode(repeat('ab',32),'hex')"
take="EXECUTE limit_take($bucket,60000000,180000000);"
pids=()
for i in {1..12}; do
  limit_sql "$take" > "$work/limit.$i" &
  pids+=("$!")
done
for pid in "${pids[@]}"; do wait "$pid"; done
[[ $(cat "$work"/limit.* | grep -c '^t|') == 3 ]]
[[ $(cat "$work"/limit.* | grep -c '^f|') == 9 ]]
deadline=$(sql -c "SELECT full_at_us FROM shanraq.rate_limits")
[[ $(limit_sql "$take") == 'f|'* ]]
[[ $(sql -c "SELECT full_at_us FROM shanraq.rate_limits") == "$deadline" ]]
[[ $(limit_sql "EXECUTE limit_take(decode(repeat('cd',32),'hex'),60000000,60000000);") == 't|60000000' ]]
sql -c "UPDATE shanraq.rate_limits SET full_at_us = (extract(epoch FROM now()) * 1000000)::bigint + 90000000 WHERE digest=$bucket"
[[ $(limit_sql "$take") == 't|'* ]]
[[ $(limit_sql "$take") == 'f|'* ]]
sql -c "UPDATE shanraq.rate_limits SET full_at_us = 0 WHERE digest=$bucket"
limit_sql "EXECUTE limit_prune;"
[[ $(sql -c "SELECT count(*) FROM shanraq.rate_limits") == 1 ]]
[[ $(limit_sql "$take") == 't|60000000' ]]
echo 'PostgreSQL rate limit concurrency, refill, isolation and cleanup checks passed.'

# Keep the framework module driver-free. Only this temporary app needs pgx.
if [[ ${SHANRAQ_TEST_BATCHES:-0} == 1 ]]; then
  # Cover the public library inside the generated apps as well. Keep pgx
  # and all generated packages outside the framework module.
  packages=shanraq.com/auth,shanraq.com/resource/admin,shanraq.com/resource/types
  covered() {
    local profile=$1 scope=$packages
    shift
    case "$profile" in
      panel) scope=shanraq.com/auth,shanraq.com/resource/admin ;;
      books) scope=shanraq.com/resource/types ;;
    esac
    go test -mod=mod -count=1 -timeout=60s -covermode=set -coverpkg="$scope" \
      -coverprofile="$work/$profile.out" "$@"
  }
  (cd "$root" && go test -count=1 -covermode=set -coverpkg="$packages" \
    -coverprofile="$work/library.out" ./auth ./resource/admin ./resource/types)
  cp "$root/scripts/testdata/postgres_batch_test.go" internal/products/
  export GOWORK=off
  go mod edit -require=github.com/jackc/pgx/v5@v5.13.0
  go test -mod=mod -count=1 -timeout=45s -v ./internal/products
  shnrq admin products --postgres
  cp "$root/scripts/testdata"/postgres_{admin,mfa}_test.go cmd/admin_products/
  cp "$root/scripts/testdata/postgres_auth_test.go" cmd/admin_products/
  covered panel -v ./cmd/admin_products
  # Two companies share a generated binary, never an account directory.
  shnrq compose -local "$root" "$root/examples/orders/blueprint.json" "$work/suite"
  (
    cd "$work/suite"
    go test -mod=mod -count=1 ./cmd/workspace
    go build -mod=mod -o workspace ./cmd/workspace
    export ADMIN_TENANTS=alpha,beta
    export ADMIN_ALPHA_DATABASE_URL="host=$PGHOST port=$PGPORT user=$PGUSER dbname=alpha sslmode=disable"
    export ADMIN_BETA_DATABASE_URL="host=$PGHOST port=$PGPORT user=$PGUSER dbname=beta sslmode=disable"
    export ADMIN_ALPHA_SECURITY_KEY ADMIN_BETA_SECURITY_KEY
    ADMIN_ALPHA_SECURITY_KEY=$(printf 'ab%.0s' {1..32})
    ADMIN_BETA_SECURITY_KEY=$(printf 'cd%.0s' {1..32})
    for name in alpha beta; do
      sql -c "CREATE DATABASE $name"
      sql -d "$name" -f review.sql
      printf 'test workspace password %s' "$name" | ./workspace -tenant "$name" -bootstrap seller
      ./workspace -tenant "$name" -install-access
      [[ $(sql -d "$name" -c 'SELECT name FROM shanraq_admin.workspace') == "$name" ]]
    done
    if ./workspace -install-access; then exit 1; fi
    if ADMIN_ALPHA_DATABASE_URL="$ADMIN_BETA_DATABASE_URL" ADMIN_BETA_DATABASE_URL="$ADMIN_ALPHA_DATABASE_URL" \
        ./workspace -tenant alpha -install-access; then exit 1; fi
    source "$root/scripts/testdata/directory.sh"
    cp "$root/scripts/testdata"/postgres_{suite,mfa}_test.go cmd/workspace/
    covered suite -v ./cmd/workspace
    echo 'Composed workspace registry and database binding checks passed.'
  )
  bash "$root/examples/orders/generate.sh" "$work/desk" --workflow
  (
    cd "$work/desk"
    sql -f review.sql
    sql -c "CREATE DATABASE other_desk"
    sql -d other_desk -f review.sql
    sql -d other_desk -f "$root/postgres/migrations/000000_runtime.up.sql"
    cp "$root/scripts/testdata"/postgres_{workflow,mfa}_test.go cmd/admin_orders/
    covered orders -v ./cmd/admin_orders
    # Force WAL recovery in this script's own disposable cluster only.
    pg_ctl -D "$work/db" -m immediate -w stop
    start_cluster
    [[ $(sql -c "SELECT status FROM orders WHERE reference='X'") == shipped ]]
    [[ $(sql -d other_desk -c "SELECT status FROM orders WHERE reference='X'") == pending ]]
    [[ $(sql -c "SELECT count(*) FROM shanraq_admin.events WHERE model='orders' AND reviewer IS NOT NULL AND seen_at IS NULL AND actor='clerk'") == 1 ]]
    [[ $(sql -c "SELECT count(*) FROM shanraq_admin.events WHERE model='orders' AND reviewer IS NOT NULL AND seen_at IS NOT NULL AND actor='seller'") == 1 ]]
    echo 'Order desk crash recovery, decision receipts and company isolation checks passed.'
  )
fi

# Exercise generated types, relations and incremental DDL in the isolated cluster.
shnrq resource authors name:string
shnrq resource tags name:string
specs=(key:uuid day:date created:datetime amount:decimal price:money 'state:enum(draft,live)' details:jsonb 'words:string[]' 'counts:int64[]' 'flags:bool[]' 'author_id:ref(authors)' 'profile_id:one(authors)' 'labels:many(tags)')
shnrq resource books "${specs[@]}"
shnrq admin books
shnrq migrate | sql
sql -c "INSERT INTO authors(name) VALUES ('A'),('B'); INSERT INTO tags(name) VALUES ('T');"
sql -f seeds/books.sql
shnrq evolve books "${specs[@]}" 'note:string?'
shnrq evolve books "${specs[@]}" 'note:string?'
shnrq json books
for iteration in 1 2; do shnrq migrate | sql; done
[[ $(sql -c 'SELECT count(*) FROM books WHERE note IS NULL') == 1 ]]
if sql -c 'UPDATE books SET author_id=999' 2>"$work/fk.log"; then exit 1; fi
if sql -c "UPDATE books SET state='other'" 2>"$work/enum.log"; then exit 1; fi
if sql -f seeds/books.sql 2>"$work/unique.log"; then exit 1; fi
grep -q 'foreign key' "$work/fk.log"
grep -q 'check constraint' "$work/enum.log"
grep -q 'unique constraint' "$work/unique.log"
if [[ ${SHANRAQ_TEST_BATCHES:-0} == 1 ]]; then
  cp "$root/scripts/testdata/postgres_types_test.go" internal/books/
  covered books -v ./internal/books
fi
# Tightening fails until every existing row has been backfilled.
shnrq evolve books "${specs[@]}" note:string
if shnrq migrate | sql 2>"$work/null.log"; then exit 1; fi
grep -q 'contains null values' "$work/null.log"
sql -c "UPDATE books SET note='backfilled' WHERE note IS NULL"
shnrq migrate | sql
[[ $(sql -c "SELECT is_nullable FROM information_schema.columns WHERE table_name='books' AND column_name='note'") == NO ]]
downs=(migrations/*_alter_books.down.sql)
[[ ${#downs[@]} == 2 ]]
sql -f "${downs[1]}"
sql -f "${downs[0]}"
sql -f migrations/*_create_books.down.sql
echo "PostgreSQL generated schema, constraints and rollback checks passed."

if [[ ${SHANRAQ_TEST_BATCHES:-0} == 1 ]]; then
  python3 -B "$root/scripts/postgres_coverage.py" "$work" "$root/bin/audit/postgres.out"
fi
