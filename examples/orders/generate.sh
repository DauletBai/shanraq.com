#!/usr/bin/env bash
# Generate an independent order desk from this checkout. Never connect to a database here.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
dest=${1:?Pass a new directory for the orders application}
[[ "$dest" == /* ]] || dest="$PWD/$dest"
if [[ -e "$dest" || -L "$dest" ]]; then
  echo "Choose a new directory." >&2
  exit 1
fi
if [[ $# -gt 2 || (${2:-} != "" && ${2:-} != --workflow) ]]; then
  echo "Usage: generate.sh DEST [--workflow]" >&2
  exit 1
fi
cli="$root/bin/shnrq"
"$cli" new -local "$root" "$dest" example.org/orderdesk --template api
cd "$dest"
order=(orders reference:string 'status:enum(pending,paid,shipped,cancelled)' placed_at:datetime usd_cents:money 'weight_kg:decimal?')
if [[ ${2:-} == --workflow ]]; then
  "$cli" resource customers name:string
  order+=('customer_id:ref(customers)')
fi
"$cli" resource "${order[@]}"
"$cli" admin orders --postgres
if [[ ${2:-} == --workflow ]]; then
  cp "$root/examples/orders/workflow.go.tmpl" cmd/admin_orders/workflow.go
  cp "$root/examples/orders/drafts.json" "$root/examples/orders/customers.sql" .
  cp "$root"/examples/orders/000003_order_rules.*.sql migrations/
else
  cp "$root/examples/orders/orders.json" .
fi
go mod edit -require=github.com/jackc/pgx/v5@v5.13.0
go build -mod=mod -o ./panel ./cmd/admin_orders
"$cli" migrate > review.sql
echo "Inspect review.sql before applying it. Use an empty test database."
