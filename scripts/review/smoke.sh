#!/usr/bin/env bash
# Check the load generator and the real server entry point, without publishing results.
set -euo pipefail
cd "$(dirname "$0")"
command -v k6 >/dev/null || { echo "Install k6 to exercise the load generator." >&2; exit 1; }
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-catalog.XXXXXXXX")
pid=
stop() {
  if [[ -n $pid ]]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
    pid=
  fi
}
trap 'stop; rm -rf -- "$work"' EXIT
GOWORK=off go build -mod=readonly -o "$work/catalog" .
export K6_NO_USAGE_REPORT=true
for app in shanraq gin fiber laravel; do
  REVIEW_ADDR=127.0.0.1:0 "$work/catalog" "$app" > "$work/server" 2>&1 &
  pid=$!
  url=
  for ((i=0;i<100;i++)); do
    url=$(sed -n "s/.*serving $app on \\(127.0.0.1:[0-9]*\\)$/http:\\/\\/\\1/p" "$work/server")
    if [[ -n $url ]] && curl -q --noproxy '*' -fsS --max-time 1 "$url/products" >/dev/null; then break; fi
    sleep .05
  done
  [[ -n $url ]] && kill -0 "$pid" || { cat "$work/server"; exit 1; }
  for route in /products /products/2; do
    echo "$app $route"
    k6 run --quiet --no-usage-report -e REVIEW_ORIGIN="$url" -e REVIEW_ROUTE="$route" \
      -e REVIEW_RATE=30 -e REVIEW_SECONDS=2 catalog.js > "$work/run" || { cat "$work/run"; exit 1; }
    grep -E 'http_reqs|200 with exact' "$work/run"
  done
  stop
done
