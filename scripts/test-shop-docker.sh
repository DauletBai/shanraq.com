#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../examples/shop"
command -v docker >/dev/null || { echo "Docker with Compose v2 or newer is required." >&2; exit 1; }
docker compose version
docker info >/dev/null
export SHOP_PASSWORD=$(openssl rand -hex 24)
export SHOP_PORT=0
project="review-$(openssl rand -hex 8)"
compose() { docker compose -p "$project" "$@"; }
compose config -q
trap 'compose down --volumes --rmi local' EXIT
compose up --build -d --wait
url="http://$(compose port shop 8091)"
request() { curl -q --noproxy '*' -fsS --max-time 8 "$@"; }
request --retry 8 --retry-connrefused --retry-delay 1 "$url/healthz"
request "$url/api/products" | grep -Fq 'Morning Assam'
order() {
  request -H 'Content-Type: application/json' --data '{"request_id":"08a6fa36-c166-42ad-9628-000000000001","lines":[{"id":1,"quantity":2}]}' "$url/api/orders"
}
receipt=$(order)
[[ $receipt == *'"total_cents":2400'* ]]
[[ $(order) == "$receipt" ]]
[[ $(compose exec -T db psql -U shop -Atc 'SELECT stock FROM products WHERE id=1') == 10 ]]
echo 'Container checkout and exact retry passed.'
