#!/usr/bin/env bash
# Moves the database to the Postgres major of the compose files by dump and restore.
#
# Since Postgres 18 each major keeps its cluster in /var/lib/postgresql/<major>/docker, and the image of a new major
# refuses to start while the cluster of an older one is there. This step dumps the old cluster with the previous image,
# moves it aside to <old>/docker-before-<new> (renaming it back restores it), restores the dump into the new major and
# checks the row counts. It does nothing on a fresh volume or when the new cluster exists already. deploy.sh and
# dev:up run it before anything starts Postgres.
#
# Environment:
#   COMPOSE_FILES                compose files as for deploy.sh (default: compose.yaml and compose.prod.yaml)
#   COMPOSE_PROJECT_NAME         compose project, as docker compose reads it
#   GETAFJOB_PG_PREVIOUS_IMAGE   image of the previous major; keep the default at the last image of that major
#   GETAFJOB_PG_UPGRADE_DIR      where the dump files go (default: backups/pg-upgrade)
set -euo pipefail
export MSYS_NO_PATHCONV=1

previous="${GETAFJOB_PG_PREVIOUS_IMAGE:-postgres:18.6-alpine@sha256:10a5c69a83035ab5239f5620d708520e8b28f5aa1f2b20143e6024532edadfb5}"
read -r -a files <<< "${COMPOSE_FILES:--f deploy/compose.yaml -f deploy/compose.prod.yaml}"
compose=(docker compose "${files[@]}")
major() { sed -nE 's/^postgres:([0-9]+).*/\1/p' <<< "$1"; }

new_major="$(major "$("${compose[@]}" config --images | grep -m1 '^postgres:' || true)")"
old_major="$(major "$previous")"
if [ -z "$new_major" ] || [ -z "$old_major" ]; then
  echo "pg-upgrade: no postgres image in the compose files or GETAFJOB_PG_PREVIOUS_IMAGE" >&2
  exit 1
fi
[ "$new_major" -gt "$old_major" ] || exit 0

# A container of the postgres service gives access to its volume, whichever image it runs.
"${compose[@]}" create --no-recreate postgres >/dev/null 2>&1
cid="$("${compose[@]}" ps -aq postgres | head -n1)"
clusters="$(docker run --rm --volumes-from "$cid" --entrypoint ls "$previous" /var/lib/postgresql)"
if grep -qx "$new_major" <<< "$clusters" || ! grep -qx "$old_major" <<< "$clusters"; then
  exit 0
fi

dir="${GETAFJOB_PG_UPGRADE_DIR:-backups/pg-upgrade}/$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p "$dir"
echo "==> Postgres $old_major to $new_major: dump and restore (files in $dir)"

# Exact row counts of every table; the bootstrap user is a superuser, so row level security does not hide rows.
count_sql="SELECT count(*) || ' tables, ' || coalesce(sum((xpath('/row/c/text()', query_to_xml(format(
  'SELECT count(*) AS c FROM %I.%I', schemaname, tablename), false, true, '')))[1]::text::bigint), 0) || ' rows'
  FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')"

"${compose[@]}" stop serve worker postgres >/dev/null 2>&1 || "${compose[@]}" stop postgres >/dev/null

old="${COMPOSE_PROJECT_NAME:-getafjob}-pg${old_major}-dump"
docker rm -f "$old" >/dev/null 2>&1 || true
trap 'docker rm -f "$old" >/dev/null 2>&1 || true' EXIT
docker run -d --name "$old" --volumes-from "$cid" --tmpfs /var/run/postgresql --tmpfs /tmp "$previous" >/dev/null
for _ in $(seq 1 60); do
  docker exec "$old" pg_isready -U getafjob -d getafjob -q 2>/dev/null && break
  sleep 1
done
docker exec "$old" pg_isready -U getafjob -d getafjob -q

# The new cluster creates the bootstrap role itself; every other role, with its password, comes from the dump.
docker exec "$old" pg_dumpall -U getafjob --globals-only | grep -vx 'CREATE ROLE getafjob;' > "$dir/globals.sql"
docker exec "$old" pg_dump -U getafjob --format=custom --create getafjob > "$dir/getafjob.dump"
before="$(docker exec "$old" psql -U getafjob -d getafjob -Atc "$count_sql")"
docker rm -f "$old" >/dev/null
aside="/var/lib/postgresql/$old_major/docker-before-$new_major"
docker run --rm --volumes-from "$cid" --entrypoint mv "$previous" "/var/lib/postgresql/$old_major/docker" "$aside"

"${compose[@]}" up -d --wait postgres
psql=("${compose[@]}" exec -T postgres psql -U getafjob -v ON_ERROR_STOP=1 -q)
"${psql[@]}" -d postgres < "$dir/globals.sql"
"${psql[@]}" -d postgres -c 'DROP DATABASE getafjob'
"${compose[@]}" exec -T postgres pg_restore -U getafjob -d postgres --create --exit-on-error < "$dir/getafjob.dump"
after="$("${compose[@]}" exec -T postgres psql -U getafjob -d getafjob -Atc "$count_sql")"

if [ "$before" != "$after" ]; then
  echo "pg-upgrade: before $before, after $after; the $old_major cluster is untouched in $aside" >&2
  exit 1
fi
echo "==> Postgres $new_major holds $after; the $old_major cluster stays in $aside until removed by hand"
