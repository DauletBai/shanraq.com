#!/usr/bin/env bash
# Build a disposable application and exercise the release binary over loopback.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-production.XXXXXXXX")
pid=
green=
proxy=
rollout=
traffic=
supervisor=
peer=
gateway=
cleanup() {
  for child in "$gateway" "$peer" "$supervisor"; do
    if [[ -n $child ]]; then
      kill -TERM "$child" 2>/dev/null || true
      wait "$child" 2>/dev/null || true
    fi
  done
  for child in "$traffic" "$rollout" "$proxy" "$green" "$pid"; do
    if [[ -n $child ]]; then
      kill -KILL "$child" 2>/dev/null || true
      wait "$child" 2>/dev/null || true
    fi
  done
  rm -rf -- "$work"
}
trap cleanup EXIT
export GOWORK=off GOPROXY=off GOTOOLCHAIN=local
cli=$root/bin/shnrq
go build -o "$work/router" ./examples/bluegreen
"$cli" new -local "$root" "$work/shop" example.com/shop
cd "$work/shop"
"$cli" resource products name:string
RELEASE_ID=production-test.1 make release
RELEASE_ID=production-test.2 make build OUT=bin/green
go version -m bin/server > "$work/build-info"
if grep -Fq -e "$root" -e "$work" "$work/build-info"; then
  echo "Local paths found in release metadata" >&2
  exit 1
fi

# Check the unit on Linux without installing it or starting a service.
if command -v systemd-analyze >/dev/null; then
  sed "s|/opt/shanraq/server|$PWD/bin/server|g" deploy/server.service > "$work/server.service"
  systemd-analyze verify "$work/server.service"
fi

export APP_ENV=production HTTP_ADDR=127.0.0.1:0 HTTP_ACCESS_LOG=0
export HTTP_DRAIN_DELAY=2s HTTP_SHUTDOWN_TIMEOUT=3s
unset HTTP_ALLOWED_HOSTS
if bin/server -check > "$work/check.log" 2>&1; then
  echo "Production accepted a missing host list" >&2
  exit 1
fi
grep -q HTTP_ALLOWED_HOSTS "$work/check.log"
export HTTP_ALLOWED_HOSTS=app.example.com
bin/server -check
bin/server > "$work/server.log" 2>&1 &
pid=$!
for ((i=0; i<100; i++)); do
  addr=$(sed -n 's/.*"addr":"\(127\.0\.0\.1:[0-9]*\)".*/\1/p' "$work/server.log")
  if [[ -n $addr ]]; then break; fi
  sleep 0.05
done
[[ -n $addr ]] || { cat "$work/server.log" >&2; exit 1; }
status() {
  curl --noproxy '*' -sS --max-time 2 -o /dev/null -w '%{http_code}' \
    -H "Host: ${2:-app.example.com}" "http://$addr/$1"
}
[[ $(status readyz) == 200 ]]
probe=("$cli" ready -host app.example.com -json)
"${probe[@]}" -release production-test.1 "http://$addr" > "$work/ready.json"
grep -q '"ready":true,"attempts":2,"consecutive":2' "$work/ready.json"
if "${probe[@]}" -timeout 1s -release previous "http://$addr" > "$work/stale.json" 2>"$work/stale.log"; then
  echo "An unexpected release passed the deployment check" >&2
  exit 1
fi
grep -q 'release mismatch' "$work/stale.json"
[[ $(status healthz wrong.example.com) == 421 ]]
for path in api/products api/v1/products api/docs openapi.json; do
  [[ $(status "$path") == 404 ]]
done
[[ $(status static/app.css) == 200 ]]

# Route real requests through a separate front end and two release binaries.
bin/green > "$work/green.log" 2>&1 &
green=$!
for ((i=0; i<100; i++)); do
  next=$(sed -n 's/.*"addr":"\(127\.0\.0\.1:[0-9]*\)".*/\1/p' "$work/green.log")
  [[ -n $next ]] && break
  sleep 0.05
done
[[ -n $next ]] || { cat "$work/green.log" >&2; exit 1; }
export SHANRAQ_ROUTE_SOCKET="$work/route.sock"
"$work/router" -blue "production-test.1@$addr" -green "production-test.2@$next" -port 0 > "$work/router.log" &
proxy=$!
for ((i=0; i<100; i++)); do
  [[ -s $work/router.log ]] && break
  sleep 0.05
done
read -r front < "$work/router.log"
deploy=("$cli" rollout -host app.example.com -json -switch "$work/router" -smoke /)
forward=(-current "http://$addr" -candidate "http://$next" -from production-test.1 -to production-test.2)
"${deploy[@]}" "${forward[@]}" -observe 500ms "$front" > "$work/promote.json"
grep -q '"outcome":"promoted"' "$work/promote.json"
"${probe[@]}" -release production-test.2 "$front"

# An idle route must roll back even with successful smoke requests.
"$work/router" production-test.2 production-test.1
if "${deploy[@]}" "${forward[@]}" -canary -min-requests 1 -observe 200ms "$front" > "$work/idle.json" 2>"$work/idle.log"; then
  echo "An idle canary reported success" >&2
  exit 1
fi
grep -q '"outcome":"rolled_back"' "$work/idle.json"
grep -q 'insufficient candidate traffic' "$work/idle.json"
"${probe[@]}" -release production-test.1 "$front"

# Exercise all four weights with requests independent of the CLI checks.
(
  while [[ ! -e $work/stop ]]; do
    curl --noproxy '*' -fsS --max-time 2 -H 'Host: app.example.com' "$front/?sample=[1-100]" >/dev/null
    sleep 0.05
  done
) &
traffic=$!
"${deploy[@]}" "${forward[@]}" -canary -min-requests 3 -max-p95 2s -observe 1s "$front" > "$work/canary.json" || {
  cat "$work/canary.json" >&2
  exit 1
}
grep -q '"outcome":"promoted"' "$work/canary.json"
"$work/router" production-test.2 production-test.1
"${deploy[@]}" "${forward[@]}" -adaptive -min-requests 3 -max-p95 2s -p95-slack 200ms -observe 1s "$front" > "$work/adaptive.json" || {
  cat "$work/adaptive.json" >&2
  exit 1
}
grep -q '"outcome":"promoted"' "$work/adaptive.json"
grep -q '"percent":100[^}]*"baseline":' "$work/adaptive.json"
cat "$work/adaptive.json"
touch "$work/stop"
wait "$traffic"
traffic=
for share in 5 25 50 100; do
  grep -q "\"percent\":$share," "$work/canary.json"
  grep -q "\"percent\":$share," "$work/adaptive.json"
done
cat "$work/canary.json"
"${probe[@]}" -release production-test.2 "$front"

# Rehearse a new rollout and drain the new process during observation.
"$work/router" production-test.2 production-test.1
"${deploy[@]}" "${forward[@]}" -observe 10s "$front" > "$work/recover.json" 2>"$work/recover.log" &
rollout=$!
"${probe[@]}" -release production-test.2 -timeout 5s -successes 1 "$front"
kill -TERM "$green"
if wait "$rollout"; then
  echo "A failed deployment reported success" >&2
  exit 1
fi
rollout=
grep -q '"outcome":"rolled_back"' "$work/recover.json" || { cat "$work/recover.log" >&2; exit 1; }
"${probe[@]}" -release production-test.1 "$front"
wait "$green"
green=
kill -TERM "$proxy"
wait "$proxy"
proxy=
echo "Promotion and verified automatic rollback passed."

kill -TERM "$pid"
for ((i=0; i<30; i++)); do
  if [[ $(status readyz) == 503 ]]; then break; fi
  sleep 0.03
done
[[ $(status readyz) == 503 ]]
[[ $(status healthz) == 200 ]]
if "${probe[@]}" -timeout 400ms -successes 1 "http://$addr" > "$work/drain.json" 2>"$work/drain.log"; then
  echo "A draining application passed the deployment check" >&2
  exit 1
fi
grep -q '"health_status":200,"readiness_status":503' "$work/drain.json"
for ((i=0; i<150; i++)); do
  if ! kill -0 "$pid" 2>/dev/null; then break; fi
  sleep 0.05
done
if kill -0 "$pid" 2>/dev/null; then
  echo "Server did not stop within the shutdown budget" >&2
  exit 1
fi
wait "$pid"
pid=
echo "Production startup, host checks, routes and graceful shutdown passed."

# Stop a disposable replica. Its peer must serve during the restart delay.
"$cli" supervise -listen 127.0.0.1:0 -host app.example.com -release production-test.1 \
  -cluster-file "$work/replicas.json" -interval 100ms -backoff 1s -replicas 2 "$PWD/bin/server" >"$work/pool.addr" 2>"$work/pool.log" &
supervisor=$!
await_event() {
  local log=${3:-"$work/pool.log"}
  local pattern="\"msg\":\"$1\""
  if [[ -n ${4:-} ]]; then pattern="$pattern.*\"node\":\"$4\""; fi
  for ((i=0; i<150; i++)); do
    if [[ $(grep -c "$pattern" "$log") -ge $2 ]]; then return; fi
    sleep 0.05
  done
  cat "$log" >&2
  exit 1
}
await_event "replica ready" 2
read -r pool < "$work/pool.addr"
[[ $(curl --noproxy '*' -sS -o /dev/null -w '%{http_code}' -H 'Host: wrong.example.com' "$pool/") == 421 ]]
replica_pids() {
  sed -n 's/.*"msg":"replica ready".*"pid":\([0-9]*\).*/\1/p' "$work/pool.log"
}
victim=$(replica_pids | head -1)
[[ $victim =~ ^[1-9][0-9]*$ && $(ps -o ppid= -p "$victim" | tr -d ' ') == "$supervisor" ]]
kill -TERM "$victim"
await_event "replica restarting" 1
curl --noproxy '*' -fsS --max-time 3 -H 'Host: app.example.com' "$pool/?recovery=[1-100]" >/dev/null
await_event "replica ready" 3
[[ $(replica_pids | sort -u | wc -l) -eq 3 ]]
"${probe[@]}" -release production-test.1 "$pool"

# Model a second host as an independent process tree. Remove an entire
# supervisor, restore its endpoint, then remove the other supervisor.
node=("$cli" supervise -host app.example.com -release production-test.1 -interval 100ms -replicas 2)
"${node[@]}" -listen 127.0.0.1:0 "$PWD/bin/server" >"$work/peer.addr" 2>"$work/peer.log" &
peer=$!
await_event "replica ready" 2 "$work/peer.log"
read -r other < "$work/peer.addr"
"$cli" failover -listen 127.0.0.1:0 -host app.example.com -release production-test.1 \
  -cluster-file "$work/gateway.json" -interval 100ms "$pool" "$other" >"$work/gateway.addr" 2>"$work/gateway.log" &
gateway=$!
await_event "node ready" 2 "$work/gateway.log"
read -r edge < "$work/gateway.addr"
"${probe[@]}" -release production-test.1 "$edge"
# Keep sending requests through the detection window. A connection to
# the lost host can fail until its next probe removes it from rotation.
(
  while [[ ! -e $work/stop-load ]]; do
    curl --noproxy '*' -sS --max-time 3 -H 'Host: app.example.com' -o /dev/null -w '%{http_code}\n' "$edge/"
    sleep 0.01
  done
) >"$work/statuses" &
traffic=$!
for ((i=0; i<100; i++)); do
  [[ -s $work/statuses ]] && break
  sleep 0.02
done
grep -q '^200$' "$work/statuses"
kill -TERM "$supervisor"
wait "$supervisor"
supervisor=
for child in $(replica_pids); do
  if kill -0 "$child" 2>/dev/null; then echo "Replica still running" >&2; exit 1; fi
done
echo "Replica recovery, continued service and supervisor shutdown passed."
await_event "node unavailable" 1 "$work/gateway.log" "$pool"
gateway_load() {
  curl --noproxy '*' -fsS --max-time 3 -H 'Host: app.example.com' "$edge/?failover=[1-100]" >/dev/null
}
gateway_load
"${node[@]}" -listen "${pool#http://}" "$PWD/bin/server" >"$work/restored.addr" 2>"$work/restored.log" &
supervisor=$!
await_event "node ready" 3 "$work/gateway.log"
kill -TERM "$peer"
wait "$peer"
peer=
await_event "node unavailable" 1 "$work/gateway.log" "$other"
gateway_load
touch "$work/stop-load"
wait "$traffic"
traffic=
if grep -Ev '^(200|502)$' "$work/statuses"; then exit 1; fi
echo "Requests across transitions by HTTP status:"
sort "$work/statuses" | uniq -c
kill -TERM "$supervisor"
wait "$supervisor"
supervisor=
addr=${edge#http://}
for ((i=0; i<100; i++)); do
  if [[ $(status readyz) == 503 ]]; then break; fi
  sleep 0.05
done
[[ $(status healthz) == 200 && $(status readyz) == 503 && $(status '') == 503 ]]
kill -TERM "$gateway"
wait "$gateway"
gateway=
grep -q '"Restarts":1' "$work/replicas.json"
grep -q '"To":"unavailable"' "$work/gateway.json"
for report in "$work/replicas.json" "$work/gateway.json"; do
  grep -q '"Stopped":true' "$report"
  grep -q '"To":"ready"' "$report"
  if grep -qE '127\.0\.0\.1|app\.example\.com' "$report"; then exit 1; fi
done
echo "Host failover, readmission and loss of all nodes passed."

# A mislabeled release must never serve traffic or restart indefinitely.
if "$cli" supervise -listen 127.0.0.1:0 -host app.example.com -release wrong \
  -interval 50ms -replicas 1 -max-restarts 1 -backoff 50ms "$PWD/bin/server" >"$work/rejected.addr" 2>"$work/rejected.log"; then
  echo "A mismatched release exited successfully" >&2
  exit 1
fi
grep -q 'release mismatch' "$work/rejected.log"
grep -q 'all replica slots quarantined' "$work/rejected.log"
[[ $(grep -c '"msg":"replica restarting"' "$work/rejected.log") == 1 ]]
if grep -q '"msg":"replica ready"' "$work/rejected.log"; then exit 1; fi
echo "Release mismatch and restart limit passed."
