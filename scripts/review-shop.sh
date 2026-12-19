#!/usr/bin/env bash
# Test the project exactly as a CLI user receives it.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d /tmp/shanraq-kit.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT
go run ./cmd/shnrq new "$work/shop" --template ecommerce
bash "$work/shop/demo.sh" "${1:-serve}"
