#!/usr/bin/env bash
# Run either database restart checks or paired load tests on a private Docker network.
set -euo pipefail
root=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$root"
case "${1:-}" in
  ""|--faults) suite=recovery ;;
  --db-schedule) suite=sustained; mode=db-schedule ;;
  --db-batch) suite=sustained; mode=db-batch ;;
  --db-grid) suite=sustained; mode=db-grid ;;
  --predict) suite=overload; mode=predict-spikes ;;
  --predict-load) suite=overload; mode=predict-load ;;
  --predict-crud) suite=sustained; mode=predict-crud ;;
  --spikes) suite=overload; mode=isolated-spikes-4-3ms ;;
  --wait) suite=overload; mode=isolated-wait-4-3ms ;;
  --overload) suite=overload; mode=isolated-1200 ;;
  --sustained) suite=sustained; mode=isolated-crud-8 ;;
  *) exit 2 ;;
esac
source scripts/perf/docker.sh
docker_prepare
image=$(docker image inspect --format '{{.Id}}' postgres:16)
work=$(mktemp -d "${TMPDIR:-/tmp}/jet-recovery.XXXXXXXX")
docker_name=$(basename "$work" | tr '[:upper:]' '[:lower:]')
docker_net= docker_image= docker_server= db= client= fault_out=
db_limits=(--cpus=1 --memory=384m)
if [[ $suite != recovery ]]; then
  [[ $(docker info --format "{{.NCPU}}") -ge 6 ]] || { echo "Six virtual CPUs required" >&2; exit 1; }
  db_limits+=(--cpuset-cpus=4,5)
fi
cleanup() {
  local status=$?
  if [[ -n $client ]]; then docker rm -f "$client" >/dev/null || :; fi
  if [[ -n $docker_server ]]; then
    if [[ -n $fault_out ]]; then
      docker logs "$docker_server" >"$fault_out/run.log" 2>&1 || status=1
      cat "$fault_out/run.log" || status=1
    else
      docker logs "$docker_server" || :
    fi
    docker rm -f "$docker_server" >/dev/null || :
    docker_server=
  fi
  if [[ -n $db ]]; then
    if [[ -n $fault_out ]] && [[ $(docker inspect -f '{{.State.Paused}}' "$db") == true ]]; then
      docker unpause "$db" >/dev/null || :
    fi
    docker rm -fv "$db" >/dev/null || :
  fi
  docker_cleanup
  if [[ -n $fault_out ]]; then
    echo "$status" >"$fault_out/exit-status"
    # A failed preflight can leave no probe to collect logs from.
    if [[ ! -f $fault_out/run.log ]]; then exit 1; fi
    python3 -B scripts/perf/journal.py --suite faults --run "$fault_out" || {
      echo 1 >"$fault_out/exit-status"
      exit 1
    }
    exit "$status"
  fi
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP
wait_for() {
  for ((i=0; i<60; i++)); do
    if docker logs "$docker_server" 2>&1 | grep -qx "$1"; then return 0; fi
    [[ $(docker inspect --format '{{.State.Running}}' "$docker_server") == true ]] || return 1
    sleep 1
  done
  echo "Timed out waiting for $1" >&2
  return 1
}
cp scripts/perf/recovery/testdata/*.go "$work/"
(
  cd "$work"
  export GOWORK=off GOMAXPROCS=2
  go mod init shanraq.com/recovery
  go mod edit -require=shanraq.com@v0.0.0 -replace="shanraq.com=$root" -require=github.com/jackc/pgx/v5@v5.13.0
  CGO_ENABLED=0 GOOS=linux GOARCH="$docker_arch" go build -mod=mod -o probe .
  COPYFILE_DISABLE=1 tar -cf probe.tar probe
)
docker_image=$(docker import "$work/probe.tar" "$docker_name")
docker_net=$(docker network create --internal "$docker_name")
export POSTGRES_PASSWORD
POSTGRES_PASSWORD=$(openssl rand -hex 24)
db=$(docker run -d --network "$docker_net" --network-alias db --label shanraq.bench=db "${db_limits[@]}" \
  -e POSTGRES_USER=bench -e POSTGRES_PASSWORD "$image")
for ((i=0; i<45; i++)); do
  if docker exec "$db" pg_isready -h 127.0.0.1 -U bench >/dev/null; then break; fi
  sleep 1
done
docker exec "$db" pg_isready -h 127.0.0.1 -U bench
if [[ $suite != recovery ]]; then
  source scripts/perf/resources.sh
  mkdir -p bin/perf
  out=$(mktemp -d "$root/bin/perf/jet-$suite.XXXXXXXX")
  echo "Local results in $out"
  echo "$mode" >"$out/mode.txt"
  cp jethttp/adaptive.go "$out/adaptive.go.txt"
  cp jethttp/adaptive_wait.go "$out/adaptive_wait.go.txt"
  cp jethttp/adaptive_predict.go "$out/adaptive_predict.go.txt"
  { go version; echo "$image"; shasum -a 256 postgres/gate.go postgres/batch.go jethttp/adaptive.go jethttp/adaptive_wait.go jethttp/adaptive_predict.go scripts/perf/recovery/testdata/*.go; } >"$out/build.txt"
  if [[ $mode == db-* ]]; then
    settings=$(docker exec "$db" psql -XAtq -U bench -c "SHOW fsync; SHOW synchronous_commit; SHOW full_page_writes")
    printf 'fsync, synchronous_commit, full_page_writes\n%s\n' "$settings" >>"$out/build.txt"
    [[ $settings == $'on\non\non' ]] || exit 1
  fi
  benchmark_memory_check
  # A ~15s sample period can coincide with the same phase of every
  # three-by-five-second grid. Shift it and keep phase end times for review.
  pause=12
  if [[ $mode == db-* ]]; then pause=8; fi
  benchmark_monitor "$pause" >"$out/resources.log" 2>&1 &
  common=(--network "$docker_net" --read-only --user 65534:65534 --cap-drop ALL
    --security-opt no-new-privileges --cpus=2 --memory=192m -e GOMAXPROCS=2 -e JET_SUITE="$suite" -e JET_MODE="$mode")
  docker_server=$(docker run -d "${common[@]}" --label shanraq.bench=api --network-alias api \
    --cpuset-cpus=0,1 -e POSTGRES_PASSWORD "$docker_image" /probe --serve)
  wait_for ready
  client=$(docker run -d "${common[@]}" --label shanraq.bench=client \
    --cpuset-cpus=2,3 "$docker_image" /probe --client)
  docker inspect --format '{{.Id}} {{.HostConfig.CpusetCpus}} {{.HostConfig.NanoCpus}} {{.HostConfig.Memory}}' \
    "$docker_server" "$client" "$db" >>"$out/build.txt"
  status=$(docker wait "$client")
  docker logs "$client" >"$out/rounds.csv" 2>"$out/errors.log"
  if [[ $mode == db-* ]]; then
    docker logs --timestamps "$client" 2>/dev/null | cut -d, -f1-4 >"$out/phases.log"
  fi
  if [[ $status == 0 ]]; then status=$(docker wait "$docker_server"); fi
  docker logs "$docker_server" >"$out/server.log" 2>&1
  if ! benchmark_memory_check; then status=1; fi
  echo "$status" > "$out/exit-status"
  if [[ $status == 0 ]] && ! python3 -B scripts/perf/recovery/report.py "$out"; then
    status=1
    echo "$status" >"$out/exit-status"
  fi
  python3 -B scripts/perf/journal.py --suite "$suite" --run "$out"
  exit "$status"
fi
if [[ ${1:-} == --faults ]]; then
  source scripts/perf/resources.sh
  mkdir -p bin/perf
  fault_out=$(mktemp -d "$root/bin/perf/jet-faults.XXXXXXXX")
  out=$fault_out
  echo "Local results in $out"
  echo "postgres-stop-pause-crash" >"$out/mode.txt"
  settings=$(docker exec "$db" psql -XAtq -U bench -c "SHOW fsync; SHOW synchronous_commit; SHOW full_page_writes")
  { go version; echo "$image"; echo "$settings"; shasum -a 256 "$work/probe"; } >"$out/build.txt"
  [[ $settings == $'on\non\non' ]] || exit 1
  benchmark_memory_check
fi
docker_server=$(docker run -d --network "$docker_net" --label shanraq.bench=api --read-only --user 65534:65534 \
  --cap-drop ALL --security-opt no-new-privileges --cpus=1 --memory=128m \
  -e GOMAXPROCS=1 -e POSTGRES_PASSWORD "$docker_image" /probe "$@")
if [[ -n $fault_out ]]; then
  benchmark_monitor 1 >"$out/resources.log" 2>&1 &
  for fault in stop pause crash; do
    wait_for "ready-$fault"
    benchmark_memory_check
    case $fault in
      stop) docker stop -t 10 "$db" >/dev/null ;;
      pause) docker pause "$db" >/dev/null ;;
      crash) docker kill --signal=KILL "$db" >/dev/null ;;
    esac
    wait_for "unavailable-$fault"
    if [[ $fault == pause ]]; then
      docker unpause "$db" >/dev/null
    else
      docker start "$db" >/dev/null
    fi
  done
  wait_for recovered
  [[ $(docker wait "$docker_server") == 0 ]]
  benchmark_memory_check
  exit 0
fi
wait_for ready
docker stop -t 10 "$db" >/dev/null
wait_for unavailable
docker start "$db" >/dev/null
wait_for recovered
[[ $(docker wait "$docker_server") == 0 ]]
