#!/bin/sh
# Only the temporary benchmark module imports third-party code.
set -eu
cd "$(dirname "$0")/../../.."
root=$PWD
src=$root/scripts/perf/templates
work=$(mktemp -d "${TMPDIR:-/tmp}/jet-shop.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
export GOWORK=off GOMAXPROCS=2 GOFLAGS=-p=2
cp "$src/go.mod.txt" "$work/go.mod"
cp "$src/go.sum.txt" "$work/go.sum"
cp "$src/compare_test.go.txt" "$work/compare_test.go"
cp "$src/shop.qtpl" "$src/shop.templ" examples/reactive/shop.go examples/reactive/shop_html_gen.go "$work/"
cp -R examples/reactive/views "$work/"
cd "$work"
go mod edit -replace shanraq.com="$root" -require shanraq.com@v0.0.0
export GOBIN=$work/tools
go install github.com/a-h/templ/cmd/templ@v0.3.1118
go install github.com/valyala/quicktemplate/qtc@v1.8.0
"$GOBIN/templ" generate -path .
"$GOBIN/qtc" -dir .
arch=$(docker info --format '{{.Architecture}}')
case "$arch" in
  arm64|aarch64) arch=arm64 ;;
  amd64|x86_64) arch=amd64 ;;
  *) echo "Unsupported Docker architecture $arch" >&2; exit 1 ;;
esac
go version
GOOS=linux GOARCH=$arch CGO_ENABLED=0 go test -c -o bench .
docker run --rm --network none --cpuset-cpus=0-3 --cpus=4 --memory=512m \
  -e GOMAXPROCS=4 -v "$work:/bench:ro" -w /bench golang:1.27.5-bookworm sh -ec '
  i=0
  for order in "Standard Jet Quick Templ" "Jet Templ Standard Quick" \
    "Templ Quick Jet Standard" "Quick Standard Templ Jet" \
    "Quick Standard Templ Jet" "Templ Quick Jet Standard" \
    "Jet Templ Standard Quick" "Standard Jet Quick Templ"; do
    i=$((i+1))
    echo "Round $i $order"
    case "$i" in
      1|8) counts="8 64 128 256" ;;
      2|7) counts="64 256 8 128" ;;
      3|6) counts="256 128 64 8" ;;
      4|5) counts="128 8 256 64" ;;
    esac
    for clients in $counts; do
      for x in $order; do
        echo "TCP $i $x $clients"
        head -1 /sys/fs/cgroup/cpu.stat
        ./bench -test.run "^$" -test.bench "^BenchmarkShopTCP$/$x$" -test.benchtime=65536x -test.benchmem -clients "$clients"
        head -1 /sys/fs/cgroup/cpu.stat
      done
    done
    for x in $order; do
      ./bench -test.run "^$" -test.bench "^BenchmarkShop$/$x$" -test.benchtime=250ms -test.benchmem
    done
  done
  cat /sys/fs/cgroup/memory.peak /sys/fs/cgroup/memory.events'
