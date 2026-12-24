# Sourced by the local Docker database benchmarks.
benchmark_memory_check() {
  local pressure
  if [[ $OSTYPE == darwin* ]]; then
    pressure=$(sysctl -n kern.memorystatus_vm_pressure_level 2>/dev/null || :)
    if [[ $pressure == 4 ]]; then
      echo "Critical macOS memory pressure at $(date -u +%FT%TZ)" >&2
      return 1
    fi
  fi
  if [[ -f "$out/memory-critical" ]]; then
    echo "Discarding run after critical macOS memory pressure" >&2
    return 1
  fi
}

benchmark_monitor() (
  local pause=${1:-12}
  # Only sample containers attached to this run's disposable network.
  set +e
  trap - EXIT
  while [[ -d $work ]]; do
    echo "time=$(date -u +%FT%TZ)"
    if [[ $OSTYPE == darwin* ]]; then
      benchmark_memory_check || { touch "$out/memory-critical"; return 1; }
      vm_stat | grep -E 'Swapins:|Swapouts:|occupied by compressor:|page size'
      sysctl vm.swapusage kern.memorystatus_vm_pressure_level
      pmset -g therm
      pmset -g batt | head -1
      iostat -n 1 -c 2 -w 1 | tail -1 | awk '{print "disk_MB_s=" $3 " user=" $4 " system=" $5 " idle=" $6 " load1m=" $7}'
    elif [[ -r /proc/meminfo ]]; then
      grep -E '^(MemAvailable|SwapFree|SwapTotal):' /proc/meminfo
      grep -E '^(pswpin|pswpout) ' /proc/vmstat
      head -1 /proc/stat
    fi
    ids=$(docker ps -q --filter "network=$docker_net") || break
    [[ -n $ids ]] || break
    docker ps --filter "network=$docker_net" --format '{{.ID}} {{.Image}} {{.Label "shanraq.bench"}}'
    # A short-lived worker may exit between ps and stats. Never sample all containers.
    format='{{.ID}} {{.CPUPerc}} {{.MemUsage}} {{.BlockIO}} {{.NetIO}}'
    if ! docker stats --no-stream --format "$format" $ids; then
      # A worker exit can end the whole stream, including PostgreSQL.
      # Mark retries separately to avoid mixing timestamps or counting twice.
      echo "retry=$(date -u +%FT%TZ)"
      for id in $ids; do
        if [[ $(docker inspect -f '{{.State.Running}}' "$id" 2>/dev/null) == true ]]; then
          docker stats --no-stream --format "$format" "$id" || echo "unavailable=$id"
        fi
      done
    fi
    for ((tick=0;tick<pause;tick++)); do
      [[ -d $work ]] || return 0
      sleep 1
    done
  done
)
