# Sourced by frameworks.sh with a fresh temporary module.
docker_prepare() {
  local goroot
  goroot=$(go env GOROOT)
  export PATH="$goroot/bin:$PATH" GOTOOLCHAIN=local
  case "${DOCKER_HOST:-}" in ""|unix://*) ;; *) echo "Expected local Docker" >&2; exit 1 ;; esac
  case "$(docker context inspect --format '{{.Endpoints.docker.Host}}')" in unix://*) ;; *) echo "Expected a local socket" >&2; exit 1 ;; esac
  case "$(docker info --format '{{.OSType}}/{{.Architecture}}/{{.CgroupVersion}}')" in
    linux/aarch64/2|linux/arm64/2) docker_arch=arm64 ;;
    linux/x86_64/2|linux/amd64/2) docker_arch=amd64 ;;
    *) echo "Expected Linux arm64 or amd64 with cgroup v2" >&2; exit 1 ;;
  esac
}

docker_cleanup() {
  if [[ -n $docker_server ]]; then docker stop -t 2 "$docker_server" >/dev/null || :; fi
  if [[ -n $docker_net ]]; then docker network rm "$docker_net" >/dev/null || :; fi
  if [[ -n $docker_image ]]; then docker image rm "$docker_name" >/dev/null || :; fi
  rm -rf -- "$work"
}

docker_compare() {
  local names=("Echo-v5.5.0" "Gin-v1.12.0" "Fiber-v3.7.0" "Chi-v5.5.0"
    "Goravel-Gin-v1.18.1" "Laravel-Go-v0.3.0" "net/http" "Shanraq (net/http)" "Shanraq" "fasthttp-v1.78.0")
  local rounds=(0 1 2 3)
  local suite=standard
  case ${1:-} in
    --check) rounds=(-1) ;;
    --latency) suite=latency ;;
    --profile)
      suite=profile
      names=("Shanraq")
      rounds=(0)
      case ${BENCH_CONNECTIONS:=8} in
        8|128) ;;
        *) echo 'Expected BENCH_CONNECTIONS=8 or 128' >&2; exit 1 ;;
      esac
      echo "Profiling readhttp with $BENCH_CONNECTIONS connections" >&2
      ;;
    "") ;;
    *) echo "Expected --check, --latency, --profile or no option" >&2; exit 1 ;;
  esac
  docker_name=$(basename "$work" | tr '[:upper:]' '[:lower:]')
  docker_net= docker_server= docker_image=
  trap docker_cleanup EXIT
  trap 'exit 1' INT TERM HUP
  COPYFILE_DISABLE=1 tar -cf "$work/server.tar" -C "$work" compare
  docker_image=$(docker import "$work/server.tar" "$docker_name")
  docker_net=$(docker network create --internal "$docker_name")
  local opts=(--rm --network "$docker_name" --read-only --user 65534:65534 --cap-drop ALL
    --security-opt no-new-privileges --memory 512m -e BENCH_NATIVE_PROFILE=monitored -e BENCH_DOCKER_SUITE="$suite")
  local r i index name
  echo "suite=$suite revision=$BENCH_REVISION arch=$docker_arch compiler=$(go env GOVERSION) cpu=$BENCH_CPU" >&2
  shasum -a 256 "$work/compare" >&2
  if [[ ${rounds[0]} != -1 && $suite != profile ]]; then
    echo 'round,server,route,connections,requests,req_s,p50_us,p95_us,p99_us,server_cpu_pct,rss_mib,client_cpu_pct,p999_us,server_cpu_us_per_request,errors'
  fi
  for r in "${rounds[@]}"; do
    if command -v pmset >/dev/null; then pmset -g batt >&2; fi
    for i in "${!names[@]}"; do
      index=$i
      if ((r==1 || r==3)); then index=$((9-i)); fi
      if ((r>=2)); then index=$(((index+5)%10)); fi
      name=${names[index]}
      echo "round=$((r+1)) server=$name" >&2
      docker_server=$(docker run "${opts[@]}" -d --cpus 2 -e GOMAXPROCS=2 --network-alias server "$docker_name" /compare server "$name")
      if ! docker run "${opts[@]}" --cpus 4 -e GOMAXPROCS=4 -e BENCH_CONNECTIONS="${BENCH_CONNECTIONS:-}" "$docker_name" /compare client "$name" "$r"; then
        docker logs "$docker_server" >&2 || :
        exit 1
      fi
      docker stop -t 2 "$docker_server" >/dev/null
      docker_server=
    done
  done
  if command -v pmset >/dev/null; then pmset -g batt >&2; fi
}
