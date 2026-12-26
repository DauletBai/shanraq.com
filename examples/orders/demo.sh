#!/usr/bin/env bash
# Disposable local demo. Never point this script at an existing database.
set -euo pipefail
unset ORDER_WEBHOOK_URL ORDER_WEBHOOK_KEY_FILE
umask 077
root=$(cd "$(dirname "$0")/../.." && pwd)
for tool in make go initdb pg_ctl psql openssl; do
  command -v "$tool" >/dev/null || { echo "Add $tool to PATH first." >&2; exit 1; }
done
work=$(mktemp -d /tmp/shanraq-desk.XXXXXXXX)
cleanup() {
  trap - EXIT INT TERM
  for child in "$web" "$worker"; do
    if [[ -n "$child" ]]; then
      kill "$child" 2>/dev/null || true
      wait "$child" 2>/dev/null || true
    fi
  done
  if [[ -f "$work/db/postmaster.pid" ]]; then
    pg_ctl -D "$work/db" -m fast -w stop || return 1
  fi
  rm -rf -- "$work"
}
web='' worker=''
trap cleanup EXIT
trap 'exit 130' INT TERM
unset PGHOSTADDR PGSERVICE PGOPTIONS ADMIN_TENANTS
export PGHOST="$work" PGPORT=56438 PGDATABASE=postgres PGUSER=desk_demo
export GOWORK=off
make -C "$root" build
bash "$root/examples/orders/generate.sh" "$work/desk" --workflow
cd "$work/desk"
initdb -U "$PGUSER" -A trust --no-locale -E UTF8 -D "$work/db" > "$work/init.log"
pg_ctl -D "$work/db" -l "$work/server.log" -o "-c listen_addresses='' -k $work -p $PGPORT" -w start
psql -X -q -v ON_ERROR_STOP=1 -f review.sql -f "$root/postgres/migrations/000000_runtime.up.sql" -f customers.sql
export ADMIN_DATABASE_URL="host=$work port=$PGPORT dbname=postgres user=$PGUSER sslmode=disable"
export ADMIN_CERT="$work/cert.pem" ADMIN_KEY="$work/key.pem"
export ADMIN_SECURITY_KEY
ADMIN_SECURITY_KEY=$(openssl rand -hex 32)
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=localhost \
  -addext "subjectAltName=DNS:localhost,IP:127.0.0.1" \
  -keyout "$ADMIN_KEY" -out "$ADMIN_CERT" 2>"$work/cert.log" || { cat "$work/cert.log" >&2; exit 1; }
for user in seller manager director; do
  openssl rand -hex 16 > "$work/$user.password"
  ./panel -bootstrap "$user" < "$work/$user.password"
done
./panel -worker &
worker=$!
./panel &
web=$!
echo "Temporary demo only. Ctrl+C deletes this database and both accounts."
echo "Private password files: $work/seller.password and $work/manager.password and $work/director.password"
echo "Check the local certificate fingerprint before signing in."
openssl x509 -in "$ADMIN_CERT" -noout -sha256 -fingerprint
wait "$web"
