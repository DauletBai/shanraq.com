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

# Use the current driver for both builds and reject dependency drift.
docker_baseline() (
  local rev
  rev=$(git -C "$root" rev-parse --verify --end-of-options "${BENCH_BASE:-v0.1.0-rc.4}^{commit}")
  echo "baseline=$rev" >&2
  mkdir "$work/base"
  git -C "$root" archive "$rev" | tar -xf - -C "$work/base"
  cd "$work"
  cp go.mod baseline.mod
  cp go.sum baseline.sum
  go mod edit -modfile=baseline.mod -replace="shanraq.com=$work/base"
  GOOS=linux GOARCH="$docker_arch" CGO_ENABLED=0 go build -mod=readonly -modfile=baseline.mod \
    -tags=shanraq_perf -p 2 -ldflags="-s -w" -o baseline .
  go version -m baseline > baseline-modules.txt
  grep -Fq "$(printf '=>\t%s\t' "$work/base")" baseline-modules.txt
  for f in baseline-modules matched-modules; do
    grep "^$(printf '\t')dep" "$f.txt" > "$f.deps"
  done
  diff -u baseline-modules.deps matched-modules.deps >&2
  shasum -a 256 baseline >&2
)

# An overlay compares two builds of the same (possibly uncommitted) tree.
# Use the original binary for the client even if the overlay changes main.
docker_readhttp_pair() {
  if [[ -z ${BENCH_SERVER_OVERLAY:-} ]]; then
    docker_baseline
    return
  fi
  if [[ -n ${BENCH_BASE:-} || $BENCH_SERVER_OVERLAY != /* || ! -f $BENCH_SERVER_OVERLAY ]]; then
    echo 'Use an absolute BENCH_SERVER_OVERLAY path without BENCH_BASE' >&2
    exit 1
  fi
  echo "baseline=checkout compare=overlay client=baseline" >&2
  client_binary=baseline
  (
    cd "$work"
    mv compare baseline
    GOOS=linux GOARCH="$docker_arch" CGO_ENABLED=0 go build -mod=readonly -overlay="$BENCH_SERVER_OVERLAY" \
      -tags=shanraq_perf -p 2 -ldflags="-s -w" -o compare .
    go version -m compare > overlay-modules.txt
    for f in overlay-modules matched-modules; do
      grep -E "^$(printf '\t')(dep|=>)" "$f.txt" > "$f.deps"
    done
    diff -u matched-modules.deps overlay-modules.deps >&2
    shasum -a 256 "$BENCH_SERVER_OVERLAY" baseline >&2
  )
}

# Rebuild only the server. The original /compare always drives the client.
docker_toolchain() (
  cd "$work"
  local current candidate
  current=$(go env GOVERSION)
  if [[ ! ${BENCH_TOOLCHAIN:-} =~ ^go1\.[0-9]+(\.[0-9]+|rc[0-9]+|beta[0-9]+)$ || $BENCH_TOOLCHAIN == "$current" ]]; then
    echo "Set BENCH_TOOLCHAIN to a different exact Go version" >&2
    exit 1
  fi
  export GOTOOLCHAIN="$BENCH_TOOLCHAIN"
  candidate=$(go env GOVERSION)
  [[ $candidate == "$BENCH_TOOLCHAIN" ]] || exit 1
  GOOS=linux GOARCH="$docker_arch" CGO_ENABLED=0 go build -mod=readonly \
    -tags=shanraq_perf -p 2 -ldflags="-s -w" -o candidate .
  go version -m candidate > candidate-modules.txt
  for f in matched-modules candidate-modules; do
    grep -E "^$(printf '\t')(dep|=>)" "$f.txt" > "$f.deps"
  done
  diff -u matched-modules.deps candidate-modules.deps >&2
  echo "toolchain current=$current candidate=$candidate client=$current" >&2
  shasum -a 256 candidate >&2
)

docker_compare() {
  local names=("Echo-v5.5.0" "Gin-v1.12.0" "Fiber-v3.7.0" "Chi-v5.5.0"
    "Goravel-Gin-v1.18.1" "Laravel-Go-v0.3.0" "net/http" "Shanraq (net/http)" "Shanraq" "fasthttp-v1.78.0")
  local rounds=(0 1 2 3)
  local binaries=(compare)
  local client_binary=compare
  local passes=(all)
  local suite=standard jet_pair=0
  case ${1:-} in
    --check) rounds=(-1) ;;
    --latency|--high|--scale|--rate) suite=${1#--} ;;
    --pair|--tail|--split-tail|--jet-standard|--jethttp|--split-control|--extreme|--low|--medium|--idle|--fresh|--retained)
      suite=${1#--}
      if [[ $suite == jethttp || $suite == jet-standard ]]; then
        if [[ -n ${BENCH_BASE:-} || -n ${BENCH_SERVER_OVERLAY:-} ]]; then
          echo "JetHTTP requires the same checkout and stock toolchain on both sides" >&2
          exit 1
        fi
        jet_pair=1
        suite=split-tail
      fi
      if [[ $suite == split-control ]]; then
        if [[ -n ${BENCH_BASE:-} || -n ${BENCH_SERVER_OVERLAY:-} ]]; then
          echo "Control requires the same binary on both sides" >&2
          exit 1
        fi
        suite=split-tail
      fi
      if [[ $suite == split-tail ]] && (( $(docker info --format '{{.NCPU}}') < 6 )); then
        echo "Split tail diagnostics need six Linux CPUs" >&2
        exit 1
      fi
      if [[ $jet_pair == 1 ]]; then
        client_binary=baseline
        cp "$root/scripts/perf/jethttp.go.tmpl" "$work/jethttp.go"
        (
          cd "$work"
          mv compare baseline
          GOOS=linux GOARCH="$docker_arch" CGO_ENABLED=0 go build -mod=readonly -tags=shanraq_perf,shanraq_jethttp \
            -p 2 -ldflags="-s -w" -o compare .
          shasum -a 256 baseline >&2
        )
      elif [[ $1 == --split-control ]]; then
        cp "$work/compare" "$work/baseline"
        (cd "$work" && shasum -a 256 baseline >&2)
        client_binary=baseline
      else
        docker_readhttp_pair
      fi
      names=("Shanraq" "Shanraq")
      binaries=(baseline compare)
      if [[ $1 == --jet-standard ]]; then
        suite=standard
        names=(Shanraq Shanraq Fiber-v3.7.0 fasthttp-v1.78.0)
      fi
      # Start each connection-churn workload with a fresh client port pool.
      if [[ $suite == fresh ]]; then passes=(0 1); fi
      ;;
    --scheduler|--placement|--isolation|--validator)
      suite=${1#--}
      names=(Shanraq Shanraq)
      if (( $(docker info --format '{{.NCPU}}') < 6 )); then
        echo "Scheduler diagnostics need six Linux CPUs" >&2
        exit 1
      fi
      ;;
    --toolchain)
      suite=toolchain
      docker_toolchain
      names=(Shanraq Shanraq)
      binaries=(compare candidate)
      ;;
    --buffers|--clientgc)
      suite=${1#--}
      names=(Shanraq Shanraq)
      ;;
    --sustained) suite=sustained; names=(Shanraq) ;;
    --sustained-pair|--readiness)
      suite=sustained
      if [[ $1 == --readiness ]]; then
        suite=readiness
        if (( $(docker info --format '{{.NCPU}}') < 6 )); then
          echo "Readiness diagnostics need six Linux CPUs" >&2
          exit 1
        fi
      fi
      docker_readhttp_pair
      names=(Shanraq Shanraq)
      binaries=(baseline compare)
      ;;
    --generator|--rate-generator)
      suite=${1#--}
      names=(Shanraq Shanraq)
      if (( $(docker info --format '{{.NCPU}}') < 7 )); then
        echo "Generator diagnostics need seven Linux CPUs" >&2
        exit 1
      fi
      ;;
    --trace|--trace-pair)
      suite=trace
      names=("Shanraq")
      rounds=(0)
      if [[ $1 == --trace-pair ]]; then
        : "${BENCH_TRACE_DIR:?Use make perf-docker-trace-pair}"
        docker_readhttp_pair
        names=(Shanraq Shanraq)
        binaries=(baseline compare)
        rounds=(0 1)
      fi
      case ${BENCH_CONNECTIONS:=256} in
        256|512|1024) ;;
        *) echo 'Expected BENCH_CONNECTIONS=256, 512 or 1024' >&2; exit 1 ;;
      esac
      echo "Tracing readhttp list with $BENCH_CONNECTIONS connections" >&2
      ;;
    --profile)
      suite=profile
      names=("Shanraq")
      rounds=(0)
      case ${BENCH_CONNECTIONS:=8} in
        2|4|8|128|256|512) ;;
        *) echo 'Expected BENCH_CONNECTIONS=2, 4, 8, 128, 256 or 512' >&2; exit 1 ;;
      esac
      echo "Profiling readhttp with $BENCH_CONNECTIONS connections" >&2
      ;;
    "") ;;
    *) echo "Expected --jethttp, --split-tail, --validator, --readiness, --isolation, --sustained-pair, --sustained, --rate, --rate-generator, --clientgc, --extreme, --placement, --scale, --check, --trace, --trace-pair, --scheduler, --toolchain, --generator, --buffers, --latency, --high, --low, --medium, --idle, --pair, --tail, --fresh, --retained, --profile or no option" >&2; exit 1 ;;
  esac
  docker_name=$(basename "$work" | tr '[:upper:]' '[:lower:]')
  docker_net= docker_server= docker_image=
  trap docker_cleanup EXIT
  trap 'exit 1' INT TERM HUP
  COPYFILE_DISABLE=1 tar -cf "$work/server.tar" -C "$work" "${binaries[@]}"
  docker_image=$(docker import "$work/server.tar" "$docker_name")
  docker_net=$(docker network create --internal "$docker_name")
  local opts=(--rm --network "$docker_name" --read-only --user 65534:65534 --cap-drop ALL
    --security-opt no-new-privileges --memory 512m -e BENCH_NATIVE_PROFILE=monitored -e BENCH_DOCKER_SUITE="$suite")
  local r i index name binary pass placement client_cpus
  local server_opts client_opts client trace_dir
  echo "suite=$suite revision=$BENCH_REVISION arch=$docker_arch compiler=$(go env GOVERSION) cpu=$BENCH_CPU" >&2
  docker info --format 'docker_cpus={{.NCPU}} docker_memory_bytes={{.MemTotal}}' >&2
  shasum -a 256 "$work/compare" >&2
  if [[ $suite == rate || $suite == rate-generator || $suite == sustained || $suite == isolation || $suite == readiness || $suite == validator ]]; then
    local target_column=target_rps
    local io_columns=""
    if [[ $suite == sustained || $suite == isolation || $suite == readiness || $suite == validator ]]; then target_column=target_rps_5s; fi
    if [[ $suite == isolation || $suite == readiness || $suite == validator ]]; then io_columns=",server_cpuset,client_cpuset,server_syscr,server_syscw"; fi
    echo "round,server,route,connections,$target_column,verified,in_window,within_10ms,expired,woke_late,lag99_us,rtt99_us,p50_us,p99_us,p999_us,p9999_us,elapsed_us,server_cpu_pct,client_cpu_pct,server_gc,client_gc,server_throttle_us,client_throttle_us,errors$io_columns"
  elif [[ ${rounds[0]} != -1 && $suite != profile && $suite != trace ]]; then
    local extra=""
    case $suite in extreme|placement|scale|clientgc) extra=",p9999_us" ;; esac
    echo 'round,server,route,connections,requests,req_s,p50_us,p95_us,p99_us,server_cpu_pct,rss_mib,client_cpu_pct,p999_us,server_cpu_us_per_request,errors'"$extra"
  fi
  for r in "${rounds[@]}"; do
    for i in "${!names[@]}"; do
      index=$i
      if ((r==1 || r==3)); then index=$((${#names[@]}-1-i)); fi
      if ((r>=2 && ${#names[@]}==10)); then index=$(((index+5)%10)); fi
      if [[ $jet_pair == 1 && $suite == standard && $r -ge 2 ]]; then index=$(((index+2)%4)); fi
      name=${names[index]}
      binary=compare
      if [[ $jet_pair == 1 && $suite == standard ]]; then
        binary=baseline
        if ((index==1)); then binary=compare; fi
      elif ((${#binaries[@]}>1)); then binary=${binaries[index]}; fi
      client_cpus=4
      if [[ ( $suite == generator || $suite == rate-generator ) && $index == 1 ]]; then client_cpus=5; fi
      server_opts=(--cpus 2) client_opts=(--cpus "$client_cpus")
      placement=shared
      if [[ $suite == sustained && ${#binaries[@]} == 2 ]]; then placement=paired; fi
      if [[ $suite == readiness || ( $suite == isolation && $index == 0 ) ]]; then
        server_opts+=(--cpuset-cpus=0-5)
        client_opts+=(--cpuset-cpus=0-5)
      elif [[ $suite == validator || $suite == split-tail || ( ( $suite == scheduler || $suite == placement || $suite == isolation ) && $index == 1 ) ]]; then
        placement=split
        if ((r>=2)); then
          server_opts+=(--cpuset-cpus=4-5)
          client_opts+=(--cpuset-cpus=0-3)
        else
          server_opts+=(--cpuset-cpus=0-1)
          client_opts+=(--cpuset-cpus=2-5)
        fi
      fi
      if [[ $suite == generator || $suite == rate-generator ]]; then placement="client-$client_cpus"; fi
      if [[ $suite == validator ]]; then
        placement=standard
        if ((index==1)); then placement=frame; fi
      fi
      if [[ $suite == buffers ]]; then
        placement=readall
        if ((index==1)); then placement=reuse; fi
      fi
      if [[ $suite == clientgc ]]; then
        placement=gc100
        if ((index==1)); then placement=gc200; fi
        client_opts+=(-e "GOGC=${placement#gc}")
      fi
      if [[ $suite == split-tail || $suite == validator || $suite == readiness || $suite == isolation || $suite == rate-generator || $suite == clientgc || $suite == scheduler || $suite == placement || $suite == generator || $suite == buffers ]]; then
        echo "placement=$placement server_opts=${server_opts[*]} client_opts=${client_opts[*]}" >&2
      fi
      # A laptop can change power source partway through a round.
      if command -v pmset >/dev/null; then pmset -g batt >&2; fi
      echo "round=$((r+1)) server=$name build=$binary" >&2
      docker_server=$(docker run "${opts[@]}" "${server_opts[@]}" -d -e GOMAXPROCS=2 -e BENCH_CONNECTIONS="${BENCH_CONNECTIONS:-}" --network-alias server "$docker_name" "/$binary" server "$name")
      for pass in "${passes[@]}"; do
        client=(docker run "${opts[@]}" "${client_opts[@]}" -e BENCH_PLACEMENT="$placement" -e GOMAXPROCS="$client_cpus" -e BENCH_BUILD="$binary" -e BENCH_JET_PAIR="$jet_pair"
          -e BENCH_PASS="$pass" -e BENCH_CONNECTIONS="${BENCH_CONNECTIONS:-}" "$docker_name" "/$client_binary" client "$name")
        if [[ $suite == trace && ${#binaries[@]} == 2 ]]; then
          # Both rounds run the same trace workload. Each client emits a
          # complete tar stream, so keep its output separate from its peers.
          trace_dir="$BENCH_TRACE_DIR/$((r+1))-$binary"
          mkdir -m 700 "$trace_dir"
          if ! "${client[@]}" 0 > "$trace_dir/pair.tar"; then
            docker logs "$docker_server" >&2 || :
            exit 1
          fi
        elif ! "${client[@]}" "$r"; then
          docker logs "$docker_server" >&2 || :
          exit 1
        fi
      done
      docker stop -t 2 "$docker_server" >/dev/null
      docker_server=
    done
  done
  if command -v pmset >/dev/null; then pmset -g batt >&2; fi
}
