#!/usr/bin/env bash
# Local parity run only. Never connect to an existing database.
set -euo pipefail
root=$(cd "$(dirname "$0")/../../.." && pwd)
cd "$root"
source scripts/perf/docker.sh
docker_prepare
[[ $(docker info --format '{{.NCPU}}') -ge 8 ]] || exit 1
export GOMAXPROCS=2 GOWORK=off
mkdir -p bin/perf
out=$(mktemp -d "$root/bin/perf/tfb.XXXXXXXX")
echo "Local results in $out"
source scripts/perf/resources.sh
benchmark_memory_check
work=$(mktemp -d "${TMPDIR:-/tmp}/jet-tfb.XXXXXXXX")
docker_name=$(basename "$work" | tr '[:upper:]' '[:lower:]')
docker_net= docker_server= docker_image= db= client= load=
cleanup() {
 if [[ -n $docker_server ]];then docker rm -f "$docker_server" >/dev/null || :;docker_server=;fi
 if [[ -n $load ]];then docker rm -f "$load" >/dev/null || :;fi
 if [[ -n $db ]];then docker rm -fv "$db" >/dev/null || :;fi
 if [[ -n $client ]];then docker image rm "$docker_name-client" >/dev/null || :;fi
 docker_cleanup
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP
rev=523534bb61450e3522d775a749ad060753e26e3a
fetch() {
 local src=$1 dst=$work/${1##*/} hash=$2
 if [[ -n ${TFB_REF:-} ]];then
  cp "$TFB_REF/${1##*/}" "$dst"
 else
  curl -fsSL --retry 2 "https://raw.githubusercontent.com/TechEmpower/FrameworkBenchmarks/$rev/$src" -o "$dst"
 fi
 [[ $(git hash-object "$dst") == "$hash" ]] || { echo "Unexpected blob $src" >&2;exit 1; }
}
fetch toolset/wrk/query.sh 1a1dbf6461ffe0607543d814909bd34fbb74c60a
fetch toolset/databases/postgres/postgresql.conf 72c94956692b6d5a67c69cd4fabbfbcb234ff1e1
cp scripts/perf/tfb/server.go.tmpl "$work/main.go"
(
 cd "$work"
 go mod init shanraq.com/tfb
 go mod edit -go=1.27.5 -require=shanraq.com@v0.0.0 -replace="shanraq.com=$root" \
   -require=github.com/gofiber/fiber/v3@v3.7.0 -require=github.com/jackc/pgx/v5@v5.13.0 \
   -require=github.com/goccy/go-json@v0.10.3 -require=golang.org/x/sys@v0.50.0
 GOOS=linux GOARCH=$docker_arch CGO_ENABLED=0 go build -p 2 -mod=mod -ldflags="-s -w" -o app .
 go version -m app > "$out/modules.txt"
 grep -Eq 'dep[[:space:]]+github.com/gofiber/fiber/v3[[:space:]]+v3\.7\.0[[:space:]]' "$out/modules.txt"
 grep -Eq 'dep[[:space:]]+github.com/jackc/pgx/v5[[:space:]]+v5\.13\.0[[:space:]]' "$out/modules.txt"
 COPYFILE_DISABLE=1 tar cf server.tar app
)
docker_image=$(docker import "$work/server.tar" "$docker_name")
mkdir "$work/wrk"
cp scripts/perf/tfb/client.dockerfile "$work/wrk/Dockerfile"
cp "$work/query.sh" "$work/wrk/"
docker image inspect postgres:17-bookworm >/dev/null 2>&1 || docker pull postgres:17-bookworm
client=$(docker build -q -t "$docker_name-client" "$work/wrk")
docker_net=$(docker network create --internal "$docker_name")
DB_PASSWORD=$(openssl rand -hex 24)
export DB_PASSWORD
dbopts=()
while read -r k eq val;do
 [[ $eq == = && $k != \#* ]] || continue
 val=${val//\'/}
 dbopts+=(-c "$k=$val")
done < "$work/postgresql.conf"
benchmark_memory_check
db=$(docker run -d --network "$docker_name" --network-alias tfb-database \
 --cpus=2 --cpuset-cpus=6-7 --memory=1536m --shm-size=256m \
 -e POSTGRES_USER=benchmarkdbuser -e POSTGRES_DB=hello_world -e POSTGRES_PASSWORD="$DB_PASSWORD" \
 postgres:17-bookworm "${dbopts[@]}")
sql() { docker exec -i "$db" psql -XqAt -v ON_ERROR_STOP=1 -U benchmarkdbuser -d hello_world "$@"; }
for ((i=0;i<60;i++));do
 if docker exec "$db" pg_isready -h 127.0.0.1 -U benchmarkdbuser -d hello_world >/dev/null;then break;fi
 sleep 1
done
if ((i==60));then docker logs "$db";exit 1;fi
sql -c 'CREATE EXTENSION pg_stat_statements'
load=$(docker run -d --network "$docker_name" --cpus=4 --cpuset-cpus=2-5 --memory=512m \
 --cap-drop ALL --security-opt no-new-privileges --read-only --user 65534:65534 \
 -e duration=15 -e max_concurrency=512 -e 'levels=1 5 10 15 20' -e server_host=tfb-server \
 -e 'url=http://tfb-server:8080/update?q=' \
 -e 'accept=application/json,text/html;q=0.9,application/xhtml+xml;q=0.9,application/xml;q=0.8,*/*;q=0.7' \
 "$client" sleep infinity)
{
 echo "revision=$rev"
 docker image inspect --format '{{.Id}}' postgres:17-bookworm "$client" "$docker_image"
 docker exec "$load" dpkg-query -W wrk
 docker exec "$load" nproc
 sql -c 'SELECT version()'
 sql -c "SELECT name,setting FROM pg_settings WHERE name IN ('synchronous_commit','wal_level','fsync','shared_buffers','max_connections','full_page_writes') ORDER BY name"
} | tee "$out/settings.txt"
grep -qx 'synchronous_commit|off' "$out/settings.txt"
grep -qx 'max_connections|2000' "$out/settings.txt"
grep -qx 'wal_level|minimal' "$out/settings.txt"
benchmark_monitor >"$out/resources.log" 2>&1 &
r=0
for adapter in fiber jet jet fiber;do
 benchmark_memory_check
 stem="$out/$r-$adapter"
 echo "round=$r server=$adapter $(date -u)"
 if command -v pmset >/dev/null;then pmset -g batt;fi
 sql >/dev/null <<'SQL'
DROP TABLE IF EXISTS world;
CREATE TABLE World(id integer NOT NULL PRIMARY KEY, randomNumber integer NOT NULL DEFAULT 0);
SELECT setseed(0.42);
INSERT INTO World SELECT id, least(floor(random()*10000+1),10000) FROM generate_series(1,10000) AS x(id);
CHECKPOINT;
SQL
 docker_server=$(docker run -d --network "$docker_name" --network-alias tfb-server \
 --label "shanraq.bench=$r-$adapter" \
 --cpus=2 --cpuset-cpus=0-1 --memory=512m -e GOMAXPROCS=1 -e DB_PASSWORD \
 --cap-drop ALL --security-opt no-new-privileges --read-only --user 65534:65534 "$docker_image" /app "$adapter")
 for ((i=0;i<30;i++));do
  if [[ $(docker logs "$docker_server" 2>&1 | grep -c 'worker ready') == 2 ]];then break;fi
  sleep 1
 done
 if ((i==30));then docker logs "$docker_server";exit 1;fi
 for q in 2 0 foo 501 '' 1 5 10 15 20;do
  docker exec "$load" curl --noproxy '*' -fsS -H 'Host: tfb-server' "http://tfb-server:8080/update?q=$q" | python3 -B scripts/perf/tfb/check.py --verify "$q"
 done
 sql -c 'SELECT pg_stat_statements_reset()' >/dev/null
 docker exec -e "name=$adapter" "$load" bash -e /query.sh > "$stem.log" 2>&1
 docker logs "$docker_server" > "$stem.server" 2>&1
 ! grep -q 'SQL or encoding error' "$stem.server" || exit 1
 docker rm -f "$docker_server" >/dev/null
 docker_server=
 sql > "$stem.sql" <<'SQL'
SELECT sum(rows) FILTER (WHERE query LIKE 'SELECT id, randomNumber FROM World%'),
       sum(rows) FILTER (WHERE query LIKE 'UPDATE World SET randomNumber%'),
       (SELECT count(*) FROM world), (SELECT count(*) FROM world WHERE randomnumber BETWEEN 1 AND 10000)
FROM pg_stat_statements;
SQL
 r=$((r+1))
done
benchmark_memory_check
python3 -B scripts/perf/tfb/check.py "$out"
python3 -B scripts/perf/journal.py
