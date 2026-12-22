# Sourced only by run.sh for disposable, local SQL comparisons.
crud_sql() {
 docker exec -i "$docker_db" psql -XqAt -v ON_ERROR_STOP=1 -U bench -d bench "$@"
}

crud_start_db() {
 local image
 image=$(docker image inspect --format '{{.Id}}' postgres:16)
 export CRUD_PASSWORD
 CRUD_PASSWORD=$(openssl rand -hex 24)
 docker_db=$(docker run -d --network "$docker_name" --network-alias crud-db \
   --cpus=2 --cpuset-cpus=6-7 --memory=1g --shm-size=128m \
   -e POSTGRES_USER=bench -e POSTGRES_PASSWORD="$CRUD_PASSWORD" "$image" \
   -c shared_preload_libraries=pg_stat_statements -c fsync=on \
   -c synchronous_commit=on -c full_page_writes=on)
 local tries=0
 until docker exec "$docker_db" pg_isready -h 127.0.0.1 -U bench -d bench >/dev/null;do
   tries=$((tries+1))
   if (( tries > 60 ));then docker logs "$docker_db" >&2;return 1;fi
   sleep 1
 done
 crud_sql -c 'CREATE EXTENSION pg_stat_statements'
 {
   echo "image=$image"
   crud_sql -c 'SELECT version()'
   crud_sql -c "SELECT name,setting FROM pg_settings WHERE name IN ('fsync','synchronous_commit','full_page_writes','shared_buffers','wal_level') ORDER BY name"
   docker exec "$docker_db" cat /sys/fs/cgroup/cpuset.cpus.effective
 } > "$out/postgres.txt"
 for flag in fsync synchronous_commit full_page_writes;do grep -qx "$flag|on" "$out/postgres.txt";done
 grep -qx '6-7' "$out/postgres.txt"
 echo 'round,server,post,get,put,patch,delete,returned,remaining' > "$out/sql.csv"
}

crud_reset_db() {
 crud_sql >/dev/null <<'SQL'
DROP TABLE IF EXISTS items;
CREATE TABLE items(id integer PRIMARY KEY, name text NOT NULL, stock integer NOT NULL CHECK (stock >= 0));
CHECKPOINT;
SELECT pg_stat_statements_reset();
SQL
}

crud_audit_db() {
 # pg_stat_statements reports completed SQL, including warmup and
 # post-delete reads. Count changed/returned rows independently of calls.
 local actual expected warm=2048
 if ((n < warm));then warm=$n;fi
 local writes=$((2*(n+warm))) reads=$((2*(3*n+2*warm)))
 local returned=$((6*writes))
 if $mixed;then
  local cycles=$((2*(n+512)+8+128))
  writes=$((2*cycles))
  reads=$((17*cycles+4*n))
  returned=$((4*writes+17*cycles))
 fi
 actual=$(crud_sql -F, <<'SQL'
SELECT sum(calls) FILTER (WHERE query LIKE 'INSERT INTO items%'),
       sum(calls) FILTER (WHERE query LIKE 'SELECT id,name,stock FROM items%'),
       sum(calls) FILTER (WHERE query LIKE 'UPDATE items SET name=%'),
       sum(calls) FILTER (WHERE query LIKE 'UPDATE items SET stock=%'),
       sum(calls) FILTER (WHERE query LIKE 'DELETE FROM items%'),
       sum(rows), (SELECT count(*) FROM items)
FROM pg_stat_statements
WHERE query LIKE 'INSERT INTO items%' OR query LIKE 'SELECT id,name,stock FROM items%'
   OR query LIKE 'UPDATE items%' OR query LIKE 'DELETE FROM items%';
SQL
 )
 expected="$writes,$reads,$writes,$writes,$writes,$returned,0"
 if [[ $actual != "$expected" ]];then
  echo "PostgreSQL mismatch $name: expected $expected, got $actual" >&2
  return 1
 fi
 echo "$r,$name,$actual" >> "$out/sql.csv"
}

crud_audit_commits() {
 local actual
 actual=$(crud_sql -F, <<'SQL'
SELECT sum(calls),sum(rows),(SELECT count(*) FROM items)
FROM pg_stat_statements WHERE query LIKE 'INSERT INTO items%';
SQL
 )
 local total=$((2*(n+1024)))
 if [[ $actual != "$total,$total,$total" ]];then
  echo "Explicit transaction mismatch $name: $actual" >&2
  return 1
 fi
 echo "$r,$name,$actual" >> "$out/commit-audit.csv"
}

# Sample macOS host counters only between phases. Swap traffic is
# system-wide and cannot be attributed to a specific container.
crud_host_snapshot() {
 if command -v vm_stat >/dev/null && [[ $(uname -s) == Darwin ]];then
  {
   echo "round=$r pool=$name phase=$1 time=$(date -u +%FT%TZ)"
   vm_stat | grep -E 'page size|Swapins:|Swapouts:|Pages occupied by compressor:'
   sysctl vm.swapusage kern.memorystatus_vm_pressure_level || :
  } >> "$out/host.txt"
 fi
}
