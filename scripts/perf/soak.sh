#!/usr/bin/env bash
# Dedicated, loopback-only release check. Never pass a remote target.
set -euo pipefail
cd "$(dirname "$0")/../.."
export GOWORK=off GOPROXY=off LC_ALL=C
case "$OSTYPE" in
  darwin*) command -v iostat >/dev/null; sysctl -n kern.memorystatus_vm_pressure_level >/dev/null ;;
  linux*) test -r /proc/stat && test -r /proc/meminfo || exit 1 ;;
  *) echo "Host monitoring requires macOS or Linux" >&2; exit 1 ;;
esac
limit=$(ulimit -n)
if [[ $limit != unlimited && $limit -lt 2048 ]]; then
  ulimit -n 2048 || { echo 'Need at least 2048 file descriptors' >&2; exit 1; }
fi
suite=soak
timeout=4m
tests='^TestRelease(Overload|Soak)$'
case "${1:-}" in
  "") ;;
  --endurance)
    suite=endurance
    export JETHTTP_MINUTES=${JETHTTP_MINUTES:-60}
    [[ $JETHTTP_MINUTES =~ ^[1-9][0-9]{0,3}$ && $JETHTTP_MINUTES -le 1440 ]] || {
      echo 'JETHTTP_MINUTES must be 1..1440' >&2; exit 2
    }
    timeout=$((JETHTTP_MINUTES + 3))m
    tests='^TestReleaseEndurance$'
    ;;
  *) exit 2 ;;
esac
mkdir -p bin/perf
out=$(mktemp -d "$PWD/bin/perf/jet-$suite.XXXXXXXX")
echo "Local results in $out"
pid=
cleanup() {
  local status=$?
  if [[ -n $pid ]]; then
    kill "$pid" 2>/dev/null || :
    wait "$pid" 2>/dev/null || :
  fi
  rm -f "$out/soak.test"
  echo "$status" >"$out/exit-status"
  if [[ -f $out/run.log ]]; then
    python3 -B scripts/perf/journal.py --suite "$suite" --run "$out" || {
      echo 1 >"$out/exit-status"
      exit 1
    }
  fi
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP
go test -c -tags=shanraq_soak -o "$out/soak.test" ./jethttp
go version >"$out/build.txt"
go tool buildid "$out/soak.test" >>"$out/build.txt"
echo "loopback-release" >"$out/mode.txt"
"$out/soak.test" -test.v -test.timeout="$timeout" -test.run="$tests" >"$out/run.log" 2>&1 &
pid=$!
while kill -0 "$pid" 2>/dev/null; do
  {
    date -u +%FT%TZ
    ps -p "$pid" -o pid=,pcpu=,rss= | awk 'NF==3 {print "pid=" $1 " cpu_pct=" $2 " rss_kib=" $3}' || {
      kill -0 "$pid" 2>/dev/null && exit 1
      break
    }
    if [[ $OSTYPE == darwin* ]]; then
      pressure=$(sysctl -n kern.memorystatus_vm_pressure_level)
      echo "kern.memorystatus_vm_pressure_level: $pressure"
      if [[ $pressure == 4 ]]; then
        echo "Critical memory pressure, stopping soak" >&2
        exit 1
      fi
      sysctl vm.swapusage
      vm_stat | grep -E 'Swapins:|Swapouts:|occupied by compressor:|page size'
      pmset -g therm
      pmset -g batt | head -1
      iostat -n 1 -c 2 -w 1 | tail -1 | awk '{print "disk_MB_s=" $3 " user=" $4 " system=" $5 " idle=" $6 " load1m=" $7}'
    else
      head -1 /proc/stat
      grep -E '^(MemAvailable|SwapFree|SwapTotal):' /proc/meminfo
      grep -E '^(pswpin|pswpout) ' /proc/vmstat
      sleep 1
    fi
  } >>"$out/resources.log"
done
status=0
wait "$pid" || status=$?
pid=
cat "$out/run.log"
if ((status)); then exit "$status"; fi
grep -q '^pid=' "$out/resources.log"
if [[ $suite == endurance ]]; then
  grep -q '^--- PASS: TestReleaseEndurance ' "$out/run.log"
  exit
fi
grep -q '^--- PASS: TestReleaseOverload ' "$out/run.log"
grep -q '^--- PASS: TestReleaseSoak ' "$out/run.log"
