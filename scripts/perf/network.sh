#!/usr/bin/env bash
# Exercise the split TLS protocol on one host before running on two machines.
set -euo pipefail
cd "$(dirname "$0")/../.."
export GOWORK=off GOPROXY=off GOMAXPROCS=2
umask 077
tmp=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-network.XXXXXXXX")
pid=
cleanup() {
  if [[ -n "$pid" ]]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" || true
  fi
  rm -rf -- "$tmp"
}
trap cleanup EXIT
mkdir -p bin/perf
go build -o "$tmp/soak" ./cmd/perf/soak
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 \
  -subj /CN=shanraq-soak.test -addext subjectAltName=DNS:shanraq-soak.test \
  -keyout "$tmp/key.pem" -out "$tmp/cert.pem"

out=bin/perf
backends=(standard read direct)
if [[ $# == 1 && $1 == --typed ]]; then
  out=$(mktemp -d bin/perf/typed-edge.XXXXXXXX)
  echo "Typed edge reports: $out"
  backends=(typed-standard typed-read)
elif [[ $# != 0 ]]; then
  echo "Usage: $0 [--typed]" >&2
  exit 1
fi
start_edge() {
  "$tmp/soak" edge -listen 127.0.0.1:0 -peer 127.0.0.1 -backend "$backend" -ttl 2m \
    -stream-stats -max-streams 8 -cert "$tmp/cert.pem" -key "$tmp/key.pem" > "$tmp/$backend.log" &
  pid=$!
  addr=
  for _ in {1..100}; do
    kill -0 "$pid" || exit 1
    addr=$(awk '/^Benchmark edge ready at / {print $5}' "$tmp/$backend.log")
    [[ -n "$addr" ]] && break
    sleep 0.1
  done
  [[ "$addr" == 127.0.0.1:* ]] || { echo "Edge did not start" >&2; exit 1; }
}

stop_edge() {
  kill "$pid"
  wait "$pid"
  pid=
}

for backend in "${backends[@]}"; do
  for protocol in h1 h2; do
    # A different TLS protocol can change the upstream User-Agent.
    # Start with a fresh pool instead of changing headers on a warm socket.
    if [[ -z "$pid" ]]; then start_edge; fi
    args=(-protocol "$protocol")
    path="$out/network-$backend.json"
    expected="HTTP/1.1"
    resumed=7
    if [[ "$protocol" == h2 ]]; then
      args+=(-connections 2)
      path="$out/network-$backend-h2.json"
      expected="HTTP/2"
      resumed=1
    fi
    "$tmp/soak" -connect "$addr" -cert "$tmp/cert.pem" "${args[@]}" -resume \
      -json -rate 1000 -workers 8 -windows 1 -out "$path"
    "$tmp/soak" -report "$path" > "$tmp/replay.txt"
    grep -Fq "$expected via TLS" "$tmp/replay.txt"
    grep -Fq "$backend backend" "$tmp/replay.txt"
    grep -Fq "TLS handshake" "$tmp/replay.txt"
    grep -Fq "$resumed resumed" "$tmp/replay.txt"
    grep -Fq "Server allocations per verified request" "$tmp/replay.txt"
    grep -Fq "by largest component" "$tmp/replay.txt"
    grep -Fq "≥2 ms or missed" "$tmp/replay.txt"
    grep -Fq "Handler overlap at entry" "$tmp/replay.txt"
    if [[ "$protocol" == h2 ]]; then
      grep -Fq "HTTP/2 limit 8 streams" "$tmp/replay.txt"
    fi
    if [[ "$backend" == direct ]]; then
      grep -Fq "TLS 1.3 direct backend" "$tmp/replay.txt"
    else
      grep -Fq "Upstream keep-alive" "$tmp/replay.txt"
    fi
    if [[ $backend == typed-* ]]; then stop_edge; fi
  done
  # Keep the six archived comparisons on the same timer. Exercise
  # alternative generator timers separately on the direct listener.
  if [[ "$backend" == direct ]]; then
    for timer in lead nanosleep; do
      args=(-lead 250us)
      expected="Generator lead 250µs"
      if [[ "$timer" == nanosleep ]]; then
        [[ "$(uname -s)" == Linux ]] || continue
        args=(-nanosleep)
        expected="Generator timer Linux nanosleep"
      fi
      "$tmp/soak" -connect "$addr" -cert "$tmp/cert.pem" -protocol h2 -connections 2 \
        -json -rate 1000 -workers 8 -windows 1 "${args[@]}" -out "$tmp/$timer.json"
      "$tmp/soak" -report "$tmp/$timer.json" > "$tmp/replay.txt"
      grep -Fq "$expected" "$tmp/replay.txt"
    done
  fi
  if [[ -n "$pid" ]]; then stop_edge; fi
done
