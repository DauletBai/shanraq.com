#!/bin/sh
# Run from the repository root with a local Linux Docker engine.
set -eu
case "${DOCKER_HOST:-}" in
    ""|unix://*) ;;
    *) echo "Use a local Docker host" >&2; exit 1 ;;
esac
case "$(docker context inspect --format '{{.Endpoints.docker.Host}}')" in
    unix://*) ;;
    *) echo "Use a local Docker socket" >&2; exit 1 ;;
esac
case "$(docker info --format '{{.OSType}}/{{.Architecture}}')" in
    linux/aarch64|linux/arm64) arch=arm64 ;;
    linux/x86_64|linux/amd64) arch=amd64 ;;
    *) echo "Expected Linux arm64 or amd64" >&2; exit 1 ;;
esac
tmp=$(mktemp -d)
name="shnrq-check-$(basename "$tmp" | tr '[:upper:]' '[:lower:]')"
network=
image=
server=
cleanup(){
    if [ -n "$server" ]; then docker stop -t 3 "$server" >/dev/null || :;fi
    if [ -n "$network" ]; then docker network rm "$network" >/dev/null || :;fi
    if [ -n "$image" ]; then docker image rm "$name" >/dev/null || :;fi
    rm -f "$tmp/main.go" "$tmp/check" "$tmp/check.tar"
    rmdir "$tmp"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
cp scripts/perf/public_http.go.tmpl "$tmp/main.go"
GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -p 2 -trimpath -o "$tmp/check" "$tmp/main.go"
COPYFILE_DISABLE=1 tar -cf "$tmp/check.tar" -C "$tmp" check
image=$(docker import "$tmp/check.tar" "$name")
network=$(docker network create --internal "$name")
run(){
    docker run --rm --network "$name" --read-only --cap-drop ALL --security-opt no-new-privileges \
        --user 65534:65534 --cpus 2 --memory 256m -e GOMAXPROCS=2 "$@"
}
echo 'engine,connections,requests,requests_per_s,p50_ms,p99_ms'
for engine in stdlib native native stdlib native stdlib stdlib native; do
    setting=HTTP_NATIVE=0
    if [ "$engine" = native ]; then setting=HTTP_PUBLIC_NATIVE=1; fi
    server=$(run -d --network-alias server -e "$setting" -e APP_ENV=production \
        -e HTTP_ADDR=0.0.0.0:8080 -e HTTP_ALLOWED_HOSTS=example.test "$name" /check)
    run "$name" /check "$engine"
    docker stop -t 5 "$server" >/dev/null
    server=
done
