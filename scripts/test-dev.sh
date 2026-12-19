#!/usr/bin/env bash
# Exercise the installed CLI against a disposable project and loopback listener.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
cli="$root/bin/shnrq"
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-dev.XXXXXXXX")
pid=
cleanup() {
  if [[ -n $pid ]]; then
    kill -TERM "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf -- "$work"
}
trap cleanup EXIT
export APP_ENV=development HTTP_ADDR=127.0.0.1:0 HTTP_ACCESS_LOG=0
unset HTTP_ALLOWED_HOSTS HTTP_DRAIN_DELAY HTTP_SHUTDOWN_TIMEOUT
"$cli" new -local "$root" "$work/shop" example.com/shop
cd "$work/shop"
"$cli" page about
"$cli" resource products name:string price_tiyn:int64 active:bool
"$cli" json products
"$cli" notification report_ready
"$cli" wire
"$cli" doctor
"$cli" check
"$cli" routes > "$work/routes"
"$cli" openapi > "$work/schema"
grep -Fq '/api/v1/products/{id}' "$work/schema"
grep -Fx 'GET /about' "$work/routes"
grep -Fx 'PUT /api/products/{id}' "$work/routes"
APP_ENV=production HTTP_ALLOWED_HOSTS=app.test "$cli" routes > "$work/production"
grep -Fx 'GET /readyz' "$work/production"
if grep -q '/api/products' "$work/production"; then exit 1; fi
printf '\n' >> routes_gen.go
if "$cli" doctor > "$work/doctor" 2>&1; then exit 1; fi
grep -q 'shnrq wire' "$work/doctor"
"$cli" wire
"$cli" dev > "$work/log" 2>&1 &
pid=$!
for ((i=0;i<100;i++)); do
  url=$(sed -n 's|^Shanraq dev .*\(http://127.0.0.1:[0-9]*\).*|\1|p' "$work/log")
  if [[ -n $url ]]; then break; fi
  sleep 0.1
done
[[ -n $url ]] || { cat "$work/log"; exit 1; }
expect() {
  for ((j=0;j<150;j++)); do
    if curl --noproxy '*' -s --max-time 2 -H "Accept: ${3:-text/html}" "$url/$1" > "$work/body" &&
        grep -Fq "$2" "$work/body"; then return; fi
    sleep 0.1
  done
  cat "$work/log" >&2
  echo "Missing expected response for /$1" >&2
  exit 1
}
expect "" /__shnrq/refresh.js
expect static/shanraq.svg '@keyframes heartbeat' image/svg+xml
expect static/shanraq-light.svg '@keyframes heartbeat' image/svg+xml
expect static/pulse-still.svg 'Shanraq' image/svg+xml
expect api/docs "API explorer"
expect openapi.json '/api/v1/products' application/json
cmp "$work/body" "$work/schema"
expect missing "shnrq routes"
expect api/products '[]' application/json
# The memory and PostgreSQL-backed routes share the same text rules.
for path in api/products api/v1/products; do
  status=$(curl --noproxy '*' -sS --max-time 4 -o "$work/body" -w '%{http_code}' \
    -H 'Content-Type: application/json' -d '{"name":"a\u0000b"}' "$url/$path")
  [[ $status == 422 ]]
  grep -Fq '"name":"invalid_text"' "$work/body"
done
expect api/products '[]' application/json
# Run the product creation, pagination and filtering examples from the README.
status=$(curl -q --noproxy '*' -sS --max-time 4 -o "$work/body" -w '%{http_code}' \
  -H 'Content-Type: application/json' -d '{"name":"Tea","price_tiyn":15000,"active":true}' "$url/api/products")
[[ $status == 201 ]]
grep -Fq '{"id":1,"name":"Tea","price_tiyn":15000,"active":true}' "$work/body"
expect 'api/products?after=0&limit=20' '"price_tiyn":15000' application/json
expect 'api/v1/products?filter%5Bactive%5D=true&sort=-price_tiyn&limit=10' '"price_tiyn":15000' application/json
printf 'package main\nfunc broken(){missingSymbol()}\n' > broken.go
expect "" "broken.go:2:"
if grep -q missingSymbol "$work/body"; then exit 1; fi
# A failed build leaves the last good server running, including its data.
expect api/products '"price_tiyn":15000' application/json
printf 'package main\n' > broken.go
expect "" /__shnrq/refresh.js
expect api/products '[]' application/json
printf '{{if' > views/pages/public/about.html
expect about "views/pages/public/about.html:1"
printf '<h1>New page</h1>' > views/pages/public/about.html
expect about "New page"
kill -TERM "$pid"
wait "$pid"
pid=
echo "Developer commands, reload and recovery passed."
