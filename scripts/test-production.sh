#!/usr/bin/env bash
# Build a disposable application and exercise the release binary over loopback.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-production.XXXXXXXX")
pid=
cleanup() {
  if [[ -n $pid ]]; then
    kill -KILL "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf -- "$work"
}
trap cleanup EXIT
export GOWORK=off GOPROXY=off GOTOOLCHAIN=local
cli=$root/bin/shnrq
"$cli" new -local "$root" "$work/shop" example.com/shop
cd "$work/shop"
"$cli" resource products name:string
make release
go version -m bin/server > "$work/build-info"
if grep -Fq -e "$root" -e "$work" "$work/build-info"; then
  echo "Local paths found in release metadata" >&2
  exit 1
fi

# Check the unit on Linux without installing it or starting a service.
if command -v systemd-analyze >/dev/null; then
  sed "s|/opt/shanraq/server|$PWD/bin/server|g" deploy/server.service > "$work/server.service"
  systemd-analyze verify "$work/server.service"
fi

export APP_ENV=production HTTP_ADDR=127.0.0.1:0 HTTP_ACCESS_LOG=0
export HTTP_DRAIN_DELAY=2s HTTP_SHUTDOWN_TIMEOUT=3s
unset HTTP_ALLOWED_HOSTS
if bin/server -check > "$work/check.log" 2>&1; then
  echo "Production accepted a missing host list" >&2
  exit 1
fi
grep -q HTTP_ALLOWED_HOSTS "$work/check.log"
export HTTP_ALLOWED_HOSTS=app.example.com
bin/server -check
bin/server > "$work/server.log" 2>&1 &
pid=$!
for ((i=0; i<100; i++)); do
  addr=$(sed -n 's/.*"addr":"\(127\.0\.0\.1:[0-9]*\)".*/\1/p' "$work/server.log")
  if [[ -n $addr ]]; then break; fi
  sleep 0.05
done
[[ -n $addr ]] || { cat "$work/server.log" >&2; exit 1; }
status() {
  curl --noproxy '*' -sS --max-time 2 -o /dev/null -w '%{http_code}' \
    -H "Host: ${2:-app.example.com}" "http://$addr/$1"
}
[[ $(status readyz) == 200 ]]
[[ $(status healthz wrong.example.com) == 421 ]]
for path in api/products api/v1/products api/docs openapi.json; do
  [[ $(status "$path") == 404 ]]
done
[[ $(status static/app.css) == 200 ]]
kill -TERM "$pid"
for ((i=0; i<30; i++)); do
  if [[ $(status readyz) == 503 ]]; then break; fi
  sleep 0.03
done
[[ $(status readyz) == 503 ]]
[[ $(status healthz) == 200 ]]
for ((i=0; i<150; i++)); do
  if ! kill -0 "$pid" 2>/dev/null; then break; fi
  sleep 0.05
done
if kill -0 "$pid" 2>/dev/null; then
  echo "Server did not stop within the shutdown budget" >&2
  exit 1
fi
wait "$pid"
pid=
echo "Production startup, host checks, routes and graceful shutdown passed."
