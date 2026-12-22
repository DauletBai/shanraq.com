#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$root"
case "${1:-}" in
  ""|--check|--pair) ;;
  *) echo "usage: $0 [--check|--pair]" >&2; exit 2 ;;
esac
mode=${1:-}
source scripts/perf/docker.sh
docker_prepare
[[ $(docker info --format '{{.NCPU}}') -ge 6 ]] || exit 1
export GOMAXPROCS=2 GOWORK=off
work=$(mktemp -d "${TMPDIR:-/tmp}/jetcrud.XXXXXXXX")
docker_name=$(basename "$work" | tr '[:upper:]' '[:lower:]')
docker_net= docker_server= docker_image=
cleanup_crud() {
 if [[ -n $docker_server ]]; then
  docker rm -f "$docker_server" >/dev/null || :
  docker_server=
 fi
 docker_cleanup
}
trap cleanup_crud EXIT
trap 'exit 1' INT TERM HUP
mkdir -p bin/perf
out=$(mktemp -d "$root/bin/perf/jet-crud.XXXXXXXX")
echo "Local results in $out"
exec 2> >(tee "$out/run.log" >&2)
pins=(github.com/gofiber/fiber/v3@v3.7.0 github.com/gorilla/mux@v1.8.1 github.com/valyala/fasthttp@v1.78.0
 github.com/gin-gonic/gin@v1.12.0 go.laravel.com@v0.3.0 github.com/goravel/framework@v1.18.1 github.com/goravel/gin@v1.18.1
 github.com/labstack/echo/v5@v5.5.0 github.com/go-chi/chi/v5@v5.5.0)
for f in scripts/perf/crud/*.go.tmpl;do cp "$f" "$work/$(basename "$f" .tmpl)";done
(
 cd "$work"
 go mod init shanraq.com/crudbench
 go mod edit -require=shanraq.com@v0.0.0 -replace="shanraq.com=$root"
 for pin in "${pins[@]}";do go mod edit -require="$pin";done
 for m in '' /metric /trace /sdk /sdk/metric /exporters/otlp/otlptrace /exporters/otlp/otlptrace/otlptracehttp; do
  go mod edit -replace="go.opentelemetry.io/otel$m=go.opentelemetry.io/otel$m@v1.45.0"
 done
 go mod edit -replace=go.opentelemetry.io/otel/log=go.opentelemetry.io/otel/log@v0.20.0
 GOOS=linux GOARCH="$docker_arch" CGO_ENABLED=0 go build -p 2 -mod=mod -ldflags="-s -w" -o crud .
 go version -m crud > "$out/modules.txt"
 for pin in "${pins[@]}";do grep -Fq "$(printf 'dep\t%s\t%s\t' "${pin%@*}" "${pin#*@}")" "$out/modules.txt" || { echo "version mismatch: $pin" >&2;exit 1; };done
 shasum -a 256 crud >&2
 files=(crud)
 if [[ $mode == --pair ]]; then
  python3 - "$root" <<'PYOVERLAY'
import json,sys
from pathlib import Path
root=Path(sys.argv[1])
Path("baseline.json").write_text(json.dumps({"Replace":{
    str(root/"internal/jethttp/tcp/scope.go"):str(root/"scripts/perf/crud/testdata/scopeIII.go.tmpl")
}}))
PYOVERLAY
  GOOS=linux GOARCH="$docker_arch" CGO_ENABLED=0 go build -overlay=baseline.json -p 2 -mod=readonly -ldflags="-s -w" -o baseline .
  go version -m baseline > "$out/baseline-modules.txt"
  diff -u <(grep -E '^[[:space:]]+(dep|=>)' "$out/modules.txt") <(grep -E '^[[:space:]]+(dep|=>)' "$out/baseline-modules.txt")
  shasum -a 256 baseline >&2
  files+=(baseline)
 fi
 COPYFILE_DISABLE=1 tar -cf server.tar "${files[@]}"
)
docker_image=$(docker import "$work/server.tar" "$docker_name")
docker_net=$(docker network create --internal "$docker_name")
opts=(--network "$docker_name" --read-only --user 65534:65534 --cap-drop ALL --security-opt no-new-privileges --memory 512m)
names=(jethttp fiber fasthttp gin goravel laravel echo chi gorilla net-http)
rounds=4
if [[ $mode == --pair ]]; then
 names=(III IV)
 rounds=8
fi
n=65536
if [[ ${1:-} == --check ]];then rounds=1;n=256;fi
echo 'round,server,connections,method,requests,req_s,p50_us,p95_us,p99_us,p999_us,cpu_us,bytes_req,allocs_req,gc,rss_mib,client_cpu_pct' >"$out/rounds.csv"
for ((r=0;r<rounds;r++)); do
 sc=0-1;cc=2-5
 if (( (r/2)%2 ));then sc=4-5;cc=0-3;fi
 for ((j=0;j<${#names[@]};j++));do
  i=$(( (j+5*(r/2)) % 10 ))
  if ((r%2));then i=$((9-i));fi
  if [[ $mode == --pair ]]; then i=$(( (j+r+r/4)%2 )); fi
  name=${names[i]}
  binary=crud
  adapter=$name
  if [[ $mode == --pair ]]; then
   adapter=jethttp
   if [[ $name == III ]]; then binary=baseline; fi
  fi
  echo "round=$r server=$name CPU=$sc client=$cc" >&2
  if command -v pmset >/dev/null;then pmset -g batt >&2;fi
  docker_server=$(docker run "${opts[@]}" --cpus=2 --cpuset-cpus="$sc" -e GOMAXPROCS=2 --network-alias server -d "$docker_name" "/$binary" server "$adapter")
  docker run --rm "${opts[@]}" --cpus=4 --cpuset-cpus="$cc" -e GOMAXPROCS=4 -e SERVER_CPUS="$sc" -e CLIENT_CPUS="$cc" "$docker_name" /crud client "$name" "$r" "$n" >>"$out/rounds.csv" || { docker logs "$docker_server" >&2;exit 1; }
  docker rm -f "$docker_server" >/dev/null
  docker_server=
 done
done
if [[ $mode != --check ]];then python3 -B scripts/perf/crud/report.py "$out" $mode;fi
