#!/usr/bin/env bash
# Inspect the public library separately from the CLI, examples and test tools.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOPROXY=off LC_ALL=C
out=bin/audit
mkdir -p "$out"
go list ./... | grep -Ev '^shanraq.com/(internal|cmd|examples)(/|$)' | sort > "$out/packages.txt"
packages=()
while IFS= read -r pkg; do packages+=("$pkg"); done < "$out/packages.txt"

# Inspect the full import closure, including dependencies through internal code.
go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' "${packages[@]}" | sort > "$out/dependencies.txt"
awk '
  !/^shanraq\.com(\/|$)/ || /^shanraq\.com\/(cmd|examples|internal\/(dev|gotool|release|scaffold|sqltest))(\/|$)/ {
    print "Unexpected library dependency: " $0
    failed=1
  }
  END {exit failed}
' "$out/dependencies.txt"
echo "Public packages: ${#packages[@]}"
for pkg in "${packages[@]}"; do
  go doc -all "$pkg"
done > "$out/api.txt"

# Count statements in the library even when exercised through another package.
go test -coverpkg="$(paste -sd, "$out/packages.txt")" -coverprofile="$out/coverage.out" ./... |
  sed 's/ of statements in shanraq.com,.*$//'
go tool cover -func="$out/coverage.out" > "$out/functions.txt"
# The same block can appear in several test binaries. Count each one once.
awk '
  NR > 1 {size[$1]=$2; if ($3) hit[$1]=1}
  END {
    for (block in size) {
      pkg=block
      sub("/[^/]+$", "", pkg)
      total[pkg]+=size[block]
      covered[pkg]+=size[block]*hit[block]
    }
    for (pkg in total)
      if (total[pkg]) printf "%-32s %5.1f%%  %d/%d\n", pkg, 100*covered[pkg]/total[pkg], covered[pkg], total[pkg]
  }
' "$out/coverage.out" | sort | tee "$out/statements.txt"
tail -1 "$out/functions.txt"
# Compare the statement counts before rounding the displayed percentages.
awk '
  BEGIN {
    required["shanraq.com/auth"]=80
    required["shanraq.com/resource/admin"]=25
    required["shanraq.com/resource/types"]=100
    required["shanraq.com/distributed"]=90
    required["shanraq.com/queue"]=90
    required["shanraq.com/mail"]=90
  }
  $1 in required {
    split($3, counts, "/")
    if (counts[2] > 0 && 100 * counts[1] >= required[$1] * counts[2])
      delete required[$1]
  }
  END {
    for (pkg in required) {
      print "Missing coverage or below " required[pkg] "%: " pkg
      failed=1
    }
    exit failed
  }
' "$out/statements.txt"
echo "API reference and coverage reports in $out"
