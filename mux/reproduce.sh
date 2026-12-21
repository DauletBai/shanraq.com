#!/bin/sh
# Usage: sh reproduce.sh /path/to/clean/go guard /path/to/new-results
# GOROOT must already be built from the pinned commit.
set -eu
here=$(CDPATH= cd "$(dirname "$0")" && pwd)
root=$(CDPATH= cd "$1" && pwd)
rev=$(awk 'NR==1{print $1}' "$here/tip.txt")
test "$(git -C "$root" rev-parse HEAD)" = "$rev"
test -z "$(git -C "$root" status --porcelain --untracked-files=normal)"
export GOROOT="$root" GOMAXPROCS=2 GOFLAGS=-p=2 GOTOOLCHAIN=local GOWORK=off GOPROXY=off
export PATH="$GOROOT/bin:$PATH"
case "$2" in
 guard) file=guard_test.go.txt; stats=guard-stats.sh ;;
 candidate) file=mux_test.go.txt; stats=stats.sh ;;
 *) echo "Choose guard or candidate" >&2; exit 1 ;;
esac
mkdir "$3"
cd "$3"
work=$(pwd)
mkdir source
git -C "$root" apply --check "$here/$2.patch" "$here/benchmark.patch"
# Prepare only the patched files, without touching GOROOT.
for path in $(awk '/^--- a\//{print substr($2,3)}' "$here/$2.patch" "$here/benchmark.patch"); do
 mkdir -p "source/$(dirname "$path")"
 cp "$root/$path" "source/$path"
done
(cd source && patch -s -p1 < "$here/$2.patch" && patch -s -p1 < "$here/benchmark.patch")
python3 - <<'PY'
from pathlib import Path
import os,json
root=Path(os.environ['GOROOT'])
replace={str(root/p.relative_to('source')):str(p.resolve()) for p in Path('source').rglob('*.go')}
Path('overlay.json').write_text(json.dumps({'Replace':replace}))
PY
printf 'module example.org/muxbench\n\ngo 1.27\n' > go.mod
cp "$here/$file" mux_test.go
cp "$here/compare.go.txt" compare.go
{ date -u; uname -sm; go version; } > environment.txt
go test -short -overlay="$work/overlay.json" net/http > tests.txt
go run compare.go > original.out
go run -overlay="$work/overlay.json" compare.go > modified.out
cmp original.out modified.out
wc -l original.out
go test -c -o base mux_test.go
go test -overlay="$work/overlay.json" -c -o change mux_test.go
sh "$here/run.sh" > log
date -u >> environment.txt
sh "$here/$stats" "$work" "$(dirname "$(command -v benchstat)")"
