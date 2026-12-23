# Sourced by crud/run.sh with a fresh temporary module.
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
