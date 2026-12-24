#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$root"
case "${1:-}" in
  ""|--mixed|--check-mixed|--read-grid|--check-read-grid|--read|--check-read|--query|--check-query|--postgres64|--scaling|--check-scaling|--pools|--check-pools|--cross|--postgres-pair|--postgres|--check-postgres|--check|--pair|--backend|--cpu|--io|--single|--memory|--scope|--adaptive|--json|--scratch) ;;
  *) echo "usage: $0 [--mixed|--check-mixed|--read-grid|--check-read-grid|--read|--check-read|--query|--check-query|--postgres64|--scaling|--check-scaling|--pools|--check-pools|--cross|--postgres-pair|--postgres|--check-postgres|--check|--pair|--backend|--cpu|--io|--single|--memory|--scope|--adaptive|--json|--scratch]" >&2; exit 2 ;;
esac
mode=${1:---postgres}
postgres=false
pools=false
scaling=false
query=false
read_path=false
mixed=false
if [[ $mode == --mixed || $mode == --check-mixed ]]; then mixed=true; fi
case "$mode" in
  --read-grid|--check-read-grid|--read|--check-read) pools=true;query=true;read_path=true ;;
  --query|--check-query) pools=true;query=true ;;
  --scaling|--check-scaling) pools=true;scaling=true ;;
  --pools|--check-pools) pools=true ;;
esac
case "$mode" in
  --mixed|--check-mixed|--read-grid|--check-read-grid|--read|--check-read|--query|--check-query|--postgres64|--scaling|--check-scaling|--pools|--check-pools|--postgres-pair|--postgres|--check-postgres) postgres=true;source scripts/perf/crud/postgres.sh ;;
esac
paired=false
loopback=false
case "$mode" in
  --pair|--backend|--cpu) paired=true ;;
  --postgres-pair|--io|--single|--memory|--scope|--adaptive|--json|--scratch) paired=true; loopback=true ;;
  *) loopback=true ;;
esac
compare=false
if [[ -n ${JETHTTP_BASELINE_DIR:-} ]]; then
 [[ $mode == --cross || $mode == --postgres64 ]] || { echo "Use --cross or --postgres64 with JETHTTP_BASELINE_DIR" >&2; exit 2; }
 baseline_root=$(cd "$JETHTTP_BASELINE_DIR" && pwd -P)
 [[ -f $baseline_root/go.mod && $baseline_root != "$(pwd -P)" ]] || { echo "Expected a separate framework checkout" >&2; exit 2; }
 compare=true
 paired=true
fi
focus=false
if [[ ${JETHTTP_FOCUS:-0} == 1 ]]; then
 $compare || { echo "JETHTTP_FOCUS requires JETHTTP_BASELINE_DIR" >&2; exit 2; }
 focus=true
fi
profile=${JETHTTP_CPU_PROFILE:-}
if [[ -n $profile ]]; then
 if $compare || [[ $mode != --cross && $mode != --postgres64 ]] || [[ $profile != 8 && $profile != 128 ]]; then
  echo "Use JETHTTP_CPU_PROFILE=8 or 128 with --cross or --postgres64 and no baseline" >&2
  exit 2
 fi
fi
source scripts/perf/docker.sh
docker_prepare
[[ $(docker info --format '{{.NCPU}}') -ge 6 ]] || exit 1
if $postgres;then [[ $(docker info --format '{{.NCPU}}') -ge 8 ]] || { echo "PostgreSQL requires eight virtual CPUs" >&2;exit 1; };fi
export GOMAXPROCS=2 GOWORK=off
work=$(mktemp -d "${TMPDIR:-/tmp}/jetcrud.XXXXXXXX")
docker_name=$(basename "$work" | tr '[:upper:]' '[:lower:]')
docker_net= docker_server= docker_image= docker_db=
cleanup_crud() {
 if [[ -n $docker_server ]]; then
  docker rm -f "$docker_server" >/dev/null || :
  docker_server=
 fi
 if [[ -n $docker_db ]];then docker rm -fv "$docker_db" >/dev/null || :;fi
 docker_cleanup
}
trap cleanup_crud EXIT
trap 'exit 1' INT TERM HUP
mkdir -p bin/perf
prefix=jet-crud
if [[ -n $profile ]]; then prefix=jet-cpu; fi
out=$(mktemp -d "$root/bin/perf/$prefix.XXXXXXXX")
echo "Local results in $out"
echo "$mode" > "$out/mode.txt"
if $compare; then echo "$mode-paired" > "$out/mode.txt"; fi
if $focus; then echo "$mode-focus" > "$out/mode.txt"; fi
if [[ -n $profile ]]; then echo "$mode-profile-$profile" > "$out/mode.txt"; fi
finish_crud() {
 local rc=$?
 cleanup_crud
 echo "$rc" > "$out/exit-status"
 if [[ -n $profile ]]; then exit "$rc"; fi
 python3 -B "$root/scripts/perf/journal.py" --run "$out" || { if [[ $rc == 0 ]]; then rc=1; fi; }
 exit "$rc"
}
trap finish_crud EXIT
exec 2> >(tee "$out/run.log" >&2)
pins=(github.com/gofiber/fiber/v3@v3.7.0 github.com/gorilla/mux@v1.8.1 github.com/valyala/fasthttp@v1.78.0
 github.com/gin-gonic/gin@v1.12.0 go.laravel.com@v0.3.0 github.com/goravel/framework@v1.18.1 github.com/goravel/gin@v1.18.1
 github.com/labstack/echo/v5@v5.5.0 github.com/go-chi/chi/v5@v5.5.0)
if $postgres;then pins+=(github.com/jackc/pgx/v5@v5.13.0);fi
for f in scripts/perf/crud/*.go.tmpl;do cp "$f" "$work/$(basename "$f" .tmpl)";done
(
 cd "$work"
 if $postgres;then cp "$root/scripts/perf/crud/testdata/postgres.go.tmpl" store.go;fi
 if $mixed;then cp "$root/scripts/perf/crud/testdata/mixed.go.tmpl" mixed.go;fi
 if $postgres;then
  mkdir admission
  cp "$root/scripts/perf/crud/admission/gate.go" admission/
 fi
 if $pools;then cp "$root/scripts/perf/crud/testdata/commit.go.tmpl" commit.go;fi
 if [[ $mode == --backend ]]; then
  base=360864860659c77f101a0e3c63ee7dd8373b9234
  echo "JetHTTP IV baseline=$base" >&2
  mkdir control
  git -C "$root" archive "$base" go.mod internal/jethttp | tar -xf - -C control
 elif [[ $mode == --postgres-pair ]]; then
  cp "${JETHTTP_XI_ARCHIVE:-$root/bin/perf/jet-XII/xi.tar.gz}" xi.tar.gz
  echo "5a076c150aebf031e63c631cb9f7e8aa53d98a6063b179a26d187250f8e6c328  xi.tar.gz" | shasum -a 256 -c -
  echo "JetHTTP XI baseline=$(shasum -a 256 xi.tar.gz)" >&2
  mkdir control
  tar -xzf xi.tar.gz -C control
 elif [[ $mode == --adaptive ]]; then
  cp "${JETHTTP_X_ARCHIVE:-$root/bin/perf/jet-XI/x.tar.gz}" x.tar.gz
  echo "c915de2ed9886f75791b7afe214f8b8ae6d1c2489e65d2af250b6833a6834691  x.tar.gz" | shasum -a 256 -c -
  echo "JetHTTP X baseline=$(shasum -a 256 x.tar.gz)" >&2
  mkdir control
  tar -xzf x.tar.gz -C control
 elif [[ $mode == --scope ]]; then
  cp "${JETHTTP_IX_ARCHIVE:-$root/bin/perf/jet-X/ix.tar.gz}" ix.tar.gz
  echo "2ed75d6dc4f7380adb388cfbefcad771a4e080de507501c192dbec2a0b9f1db4  ix.tar.gz" | shasum -a 256 -c -
  echo "JetHTTP IX baseline=$(shasum -a 256 ix.tar.gz)" >&2
  mkdir control
  tar -xzf ix.tar.gz -C control
 elif [[ $mode == --memory ]]; then
  cp "${JETHTTP_VIII_ARCHIVE:-$root/bin/perf/jet-IX/viii.tar.gz}" viii.tar.gz
  echo "851ff11b207708320b0ddd3127ed46a13ca37692a901777197dd3d747f69ee69  viii.tar.gz" | shasum -a 256 -c -
  echo "JetHTTP VIII baseline=$(shasum -a 256 viii.tar.gz)" >&2
  mkdir control
  tar -xzf viii.tar.gz -C control
 elif [[ $mode == --single ]]; then
  cp "${JETHTTP_VII_ARCHIVE:-$root/bin/perf/jet-VIII/vii.tar.gz}" vii.tar.gz
  echo "40fda64188f397577d3aab66e082511a2be3f90c7faaa80cc6a635974bb1ba7a  vii.tar.gz" | shasum -a 256 -c -
  echo "JetHTTP VII baseline=$(shasum -a 256 vii.tar.gz)" >&2
  mkdir control
  tar -xzf vii.tar.gz -C control
 elif [[ $mode == --io ]]; then
  cp "${JETHTTP_VI_ARCHIVE:-$root/bin/perf/jet-VII/vi.tar.gz}" vi.tar.gz
  echo "ad1a1c27630f38ef96c6efc770fcdd9b4ac64d4d735435ad63607f0773e31eb7  vi.tar.gz" | shasum -a 256 -c -
  echo "JetHTTP VI baseline=$(shasum -a 256 vi.tar.gz)" >&2
  mkdir control
  tar -xzf vi.tar.gz -C control
 elif [[ $mode == --cpu ]]; then
  cp "${JETHTTP_V_ARCHIVE:-$root/bin/perf/jethttp-v.tar.gz}" v.tar.gz
  echo "27b72b776d04589e94e5df3bda61bd7c74fd4ba2dbd1e6476d0dfaf8ab4726a7  v.tar.gz" | shasum -a 256 -c -
  echo "JetHTTP V baseline=$(shasum -a 256 v.tar.gz)" >&2
  mkdir control
  tar -xzf v.tar.gz -C control
 fi
 if $paired && ! $compare && [[ $mode != --pair ]]; then
  cp "$root/scripts/perf/crud/testdata/backend.go.tmpl" jet.go
  if [[ $mode == --io ]]; then
   sed 's/AllowAnonymous: true,/AllowAnonymous: true, BatchReads: true,/' jet.go >candidate
   grep -q 'BatchReads: true' candidate
   mv candidate jet.go
  fi
 fi
 if ! $paired || $compare; then
  cp "$root/scripts/perf/crud/testdata/cross.go.tmpl" jet.go
  export GOFLAGS="-tags=shanraq_perf"
 fi
 if [[ $mode == --json || $mode == --scratch ]]; then
  sed 's/^const pointerReply = false$/const pointerReply = true/' server.go >pointer
  grep -qx 'const pointerReply = true' pointer
  if [[ $mode == --scratch ]]; then
   sed 's/^const reuseInput = false$/const reuseInput = true/' pointer >server.go
   grep -qx 'const reuseInput = true' server.go
  else
   cp pointer server.go
  fi
 fi
 if [[ -n $profile ]]; then cp "$root/scripts/perf/crud/testdata/profile.go.tmpl" profile.go; fi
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
    str(root/"internal/jethttp/tcp/factory.go"):str(root/"scripts/perf/crud/testdata/scopeIII.go.tmpl")
}}))
PYOVERLAY
  GOOS=linux GOARCH="$docker_arch" CGO_ENABLED=0 go build -overlay=baseline.json -p 2 -mod=readonly -ldflags="-s -w" -o baseline .
 elif $paired && [[ $mode != --pair ]]; then
  if [[ $mode == --io ]]; then cp "$root/scripts/perf/crud/testdata/backend.go.tmpl" jet.go; fi
  cp go.mod baseline.mod
  cp go.sum baseline.sum
  if [[ $mode == --scratch ]]; then
   cp pointer server.go
  elif [[ $mode == --json ]]; then
   cp "$root/scripts/perf/crud/server.go.tmpl" server.go
  else
   if $compare; then
    go mod edit -modfile=baseline.mod -replace="shanraq.com=$baseline_root"
   else
    go mod edit -modfile=baseline.mod -replace="shanraq.com=$work/control"
   fi
  fi
  if [[ $mode == --backend ]]; then cp "$root/scripts/perf/crud/jet.go.tmpl" jet.go; fi
  GOOS=linux GOARCH="$docker_arch" CGO_ENABLED=0 go build -modfile=baseline.mod -p 2 -mod=readonly -ldflags="-s -w" -o baseline .
 fi
 if $paired; then
  go version -m baseline > "$out/baseline-modules.txt"
  dependencies() { awk '$1=="dep" { skip=($2=="shanraq.com"); print } $1=="=>" && !skip {print}' "$1"; }
  diff -u <(dependencies "$out/modules.txt") <(dependencies "$out/baseline-modules.txt")
  shasum -a 256 baseline >&2
  files+=(baseline)
 fi
 COPYFILE_DISABLE=1 tar -cf server.tar "${files[@]}"
)
docker_image=$(docker import "$work/server.tar" "$docker_name")
docker_net=$(docker network create --internal "$docker_name")
opts=(--read-only --user 65534:65534 --cap-drop ALL --security-opt no-new-privileges --memory 512m)
names=(jethttp fiber fasthttp gin goravel laravel jet-single echo chi gorilla net-http)
server_net=(--network "$docker_name" --network-alias server)
client_net=(--network "$docker_name")
if $loopback; then opts+=(-e CRUD_BIND=127.0.0.1); fi
if $postgres;then
 source scripts/perf/resources.sh
 benchmark_memory_check
 crud_start_db
 benchmark_monitor >"$out/resources.log" 2>&1 &
 if [[ $mode == --postgres64 ]];then echo 'pool|64' >> "$out/postgres.txt";fi
 server_net+=(-e CRUD_PASSWORD)
fi
rounds=4
if [[ $mode == --cross ]];then
 source scripts/perf/resources.sh
 benchmark_memory_check
fi
if [[ -n $profile ]]; then
 source scripts/perf/crud/profile.sh
 exit 0
fi
if $pools;then
 names=(8 16 32)
 if $scaling;then
  names=(16 24 32 48 64 auto)
  balanced=(0 1 5 2 4 3)
 fi
 rounds=6
 if $query;then names=(pgx binary);rounds=8;fi
 if $read_path;then
  names=(pgx64 binary64 read64 read80)
  if [[ $mode == *read-grid ]];then names=(pgx64 binary64 binary80 pgx80);fi
  balanced=(0 1 3 2)
 fi
 echo 'round,pool,calls,returned,remaining' > "$out/commit-audit.csv"
 commit_fields='round,pool,workers,requests,acquire_us,begin_us,insert_us,commit_us,commit_p50_us,commit_p99_us,commit_p999_us'
 if $query;then commit_fields+=',transaction_p99_us';fi
 echo "$commit_fields,rows" > "$out/commits.csv"
fi
if $paired; then
 # --pair overlays only the context factory in this checkout.
 names=(XII-eager XII-polling)
 if $compare; then names=(before after); fi
 if [[ $mode == --postgres-pair ]]; then names=(XI XII);fi
 if [[ $mode == --adaptive ]]; then names=(X XII);fi
 if [[ $mode == --backend ]]; then names=(IV XII);fi
 if [[ $mode == --cpu ]]; then names=(V XII);fi
 if [[ $mode == --io ]]; then names=(VI XII);fi
 if [[ $mode == --single ]]; then names=(VII XII);fi
 if [[ $mode == --memory ]]; then names=(VIII XII);fi
 if [[ $mode == --scope ]]; then names=(IX XII);fi
 if [[ $mode == --json ]]; then names=(XII-value XII-pointer);fi
 if [[ $mode == --scratch ]]; then names=(XII-pointer XII-scratch);fi
 rounds=8
fi
if $focus; then names=(before after fiber fasthttp); rounds=4; fi
n=65536
if $postgres;then n=16384;fi
if $mixed;then names=(pgx binary hybrid scheduled);balanced=(0 1 3 2);rounds=8;n=4096;fi
if [[ $mode == --check-mixed || $mode == --check || $mode == --check-postgres || $mode == --check-pools || $mode == --check-scaling || $mode == --check-query || $mode == --check-read || $mode == --check-read-grid ]];then rounds=1;n=1024;fi
columns='round,server,connections,method,requests,req_s,p50_us,p95_us,p99_us,p999_us,cpu_us,bytes_req,allocs_req,gc,rss_mib,client_cpu_pct,syscw'
if $pools || [[ $mode == --postgres64 ]];then columns+=',pool,acquires,acquire_ns,waits,wait_ns,open_before,open_after';fi
if $mixed;then columns='round,server,connections,reads,requests,req_s,get_p99_us,write_p99_us,cpu_us,bytes_req,pool_wait_us,gate_wait_us';fi
echo "$columns" >"$out/rounds.csv"
for ((r=0;r<rounds;r++)); do
 sc=0-1;cc=2-5
 if (( (r/2)%2 ));then sc=4-5;cc=0-3;fi
 if $pools || $mixed;then
  if ((r%2));then sc=4-5;cc=0-3;else sc=0-1;cc=2-5;fi
 fi
 for ((j=0;j<${#names[@]};j++));do
  i=$(( (j + (${#names[@]}/2)*(r/2)) % ${#names[@]} ))
  # Reverse the rotated order, including when the adapter count is odd.
  if ((r%2));then i=$(( (${#names[@]}-1-j + (${#names[@]}/2)*(r/2)) % ${#names[@]} ));fi
  if $paired && ! $focus; then i=$(( (j+r+r/4)%2 )); fi
  if $read_path || $mixed;then
   # Each CPU placement sees every position and ordered pair once.
   i=$(( (balanced[j]+r/2+2*(r%2))%4 ))
  elif $query;then
   # Balance first position within each client count order and CPU placement.
   i=$(( (j+r/2+r%2)%2 ))
  elif $scaling;then
   # Williams design. Each profile follows each other profile once.
   i=$(( (balanced[j]+r)%6 ))
  elif $pools;then
   # All six permutations, each position twice per size.
   i=$(( (j+r/2)%3 ))
   if ((r%2));then i=$(( (2-j+r/2)%3 ));fi
  fi
  name=${names[i]}
  binary=crud
  adapter=$name
  server_opts=("${server_net[@]}")
  if [[ $mode == --postgres64 ]];then server_opts+=(-e CRUD_POOL=64);fi
  if $mixed;then
   adapter=jet-single
   kind=binary
   if [[ $name == pgx ]];then kind=pgx;fi
   server_opts+=(-e CRUD_POOL=64 -e "CRUD_QUERY=$kind" -e "CRUD_MIX=$name")
  fi
  if $pools;then
   adapter=jet-single
   db_opts=(-e "CRUD_POOL=$name")
   if $query;then db_opts=(-e CRUD_POOL=64 -e "CRUD_QUERY=$name");fi
   if $read_path;then
    db_opts=(-e "CRUD_POOL=${name: -2}" -e "CRUD_QUERY=${name%??}" -e "CRUD_PROFILE=$name")
   fi
   server_opts+=("${db_opts[@]}")
  fi
  if $paired && { ! $focus || [[ $name == before || $name == after ]]; }; then
   adapter=jethttp
   if $compare; then adapter=jet-single; fi
   if [[ $name == "${names[0]}" ]]; then binary=baseline; fi
  fi
  if [[ ( $mode == --cross ) && $OSTYPE == darwin* ]];then
   benchmark_memory_check
   {
    echo "round=$r pool=$name phase=start time=$(date -u +%FT%TZ)"
    vm_stat | grep -E 'Swapins:|Swapouts:|occupied by compressor:|page size'
    sysctl vm.swapusage kern.memorystatus_vm_pressure_level
    pmset -g therm
    pmset -g batt | head -1
    iostat -n 1 -c 2 -w 1 | tail -1 | awk '{print "disk_MB_s=" $3 " user=" $4 " system=" $5 " idle=" $6 " load1m=" $7}'
   } >> "$out/host.txt"
  fi
  if $postgres;then benchmark_memory_check;crud_reset_db;fi
  server_opts+=(--label "shanraq.bench=$r-$name")
  echo "round=$r server=$name CPU=$sc client=$cc" >&2
  if command -v pmset >/dev/null;then pmset -g batt >&2;fi
  if $pools || $mixed || [[ $mode == --postgres64 ]];then crud_host_snapshot start;fi
  docker_server=$(docker run "${opts[@]}" --cpus=2 --cpuset-cpus="$sc" -e GOMAXPROCS=2 "${server_opts[@]}" -d "$docker_name" "/$binary" server "$adapter")
  if $loopback; then client_net=(--network "container:$docker_server"); fi
  docker run --rm "${opts[@]}" "${client_net[@]}" --cpus=4 --cpuset-cpus="$cc" -e GOMAXPROCS=4 -e SERVER_CPUS="$sc" -e CLIENT_CPUS="$cc" "$docker_name" /crud client "$name" "$r" "$n" >>"$out/rounds.csv" || { docker logs "$docker_server" >&2;exit 1; }
  if $pools || $mixed || [[ $mode == --postgres64 ]];then crud_host_snapshot http;fi
  if $postgres;then crud_audit_db;fi
  docker rm -f "$docker_server" >/dev/null
  docker_server=
  if $pools;then
   benchmark_memory_check
   crud_reset_db
   docker run --rm "${opts[@]}" --cpus=2 --cpuset-cpus="$sc" -e GOMAXPROCS=2 "${server_opts[@]}" "$docker_name" /crud commit "$r" "$n" >>"$out/commits.csv"
   crud_host_snapshot commit
   crud_audit_commits
  fi
 done
done
if $postgres || [[ $mode == --cross ]];then benchmark_memory_check;fi
if $focus;then
 python3 -B scripts/perf/crud/report.py "$out" "$mode-focus"
elif $compare;then
 python3 -B scripts/perf/crud/report.py "$out" "$mode-paired"
elif $mixed;then
 python3 -B scripts/perf/crud/mixed.py "$out" "$mode"
elif $pools;then
 python3 -B scripts/perf/crud/pools.py "$out" "$mode"
else
 python3 -B scripts/perf/crud/report.py "$out" "$mode"
fi
