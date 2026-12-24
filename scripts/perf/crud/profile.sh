# Sourced by run.sh only for a local CPU diagnostic. Do not emit ranking rows.
n=65536
if $postgres; then
 n=16384
 crud_reset_db
 server_net+=(-e CRUD_POOL=64)
fi
docker_server=$(docker run "${opts[@]}" "${server_net[@]}" --cpus=2 --cpuset-cpus=0-1 \
 -e GOMAXPROCS=2 -d "$docker_name" /crud server jet-single)
if ! $postgres; then benchmark_monitor 6 >"$out/resources.log" 2>&1 & fi
docker run --rm "${opts[@]}" --network "container:$docker_server" --cpus=4 --cpuset-cpus=2-5 \
 -e GOMAXPROCS=4 -e SERVER_CPUS=0-1 -e CLIENT_CPUS=2-5 "$docker_name" /crud client profile "$profile" "$n"
benchmark_memory_check
# Flush pprof, with a bounded wait even if the server stops responding.
docker stop --signal=USR1 --timeout=15 "$docker_server" >/dev/null
test "$(docker wait "$docker_server")" = 0
docker logs "$docker_server" | python3 -m base64 -d >"$out/cpu.prof"
go tool pprof -top -nodecount=50 "$work/crud" "$out/cpu.prof" >"$out/top.txt"
go tool pprof -top -cum -nodecount=50 "$work/crud" "$out/cpu.prof" >"$out/cumulative.txt"
echo "Diagnostic only: $out/top.txt and $out/cumulative.txt"
