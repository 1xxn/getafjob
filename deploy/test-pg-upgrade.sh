#!/usr/bin/env bash
# Rehearsal of deploy/pg-upgrade.sh in a throwaway compose project: a cluster of the previous major with data, an app
# role and row level security moves to the major of deploy/compose.yaml; data, role and old cluster are checked, and
# a second run must do nothing.
set -euo pipefail
export MSYS_NO_PATHCONV=1

previous="$(sed -nE 's/^previous="\$\{GETAFJOB_PG_PREVIOUS_IMAGE:-(.*)\}"$/\1/p' deploy/pg-upgrade.sh)"
current="$(docker compose -f deploy/compose.yaml config --images | grep -m1 '^postgres:')"
mkdir -p tmp
dir="$(mktemp -d tmp/test-pg-upgrade-XXXXXX)"
export COMPOSE_PROJECT_NAME="getafjob-pgupgrade-test"
export COMPOSE_FILES="-f $dir/compose.yaml"
export GETAFJOB_PG_UPGRADE_DIR="$dir/dumps"

stack() {
  cat > "$dir/compose.yaml" <<EOF
services:
  postgres:
    image: $1
    environment:
      POSTGRES_USER: getafjob
      POSTGRES_DB: getafjob
      POSTGRES_PASSWORD: rehearsal
    volumes:
      - pgdata:/var/lib/postgresql
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U getafjob -d getafjob"]
      interval: 2s
      retries: 30
volumes:
  pgdata: {}
EOF
}
compose=(docker compose -f "$dir/compose.yaml")
sql() { "${compose[@]}" exec -T postgres psql -U getafjob -d getafjob -v ON_ERROR_STOP=1 -Atqc "$1"; }

cleanup() {
  "${compose[@]}" down -v >/dev/null 2>&1 || true
  rm -rf "$dir"
}
trap cleanup EXIT

echo "=== Postgres major upgrade rehearsal: ${previous%%@*} to ${current%%@*} ==="
stack "$previous"
"${compose[@]}" up -d --wait postgres
sql "CREATE ROLE app LOGIN PASSWORD 'app-secret';
  CREATE TABLE notes (id int PRIMARY KEY, owner text NOT NULL, body text NOT NULL);
  ALTER TABLE notes ENABLE ROW LEVEL SECURITY;
  CREATE POLICY own ON notes TO app USING (owner = current_user);
  GRANT SELECT ON notes TO app;
  INSERT INTO notes SELECT i, CASE WHEN i % 2 = 0 THEN 'app' ELSE 'other' END, md5(i::text) FROM generate_series(1, 1000) i;"
"${compose[@]}" stop postgres >/dev/null

stack "$current"
deploy/pg-upgrade.sh

test "$(sql 'SHOW server_version_num' | cut -c1-2)" = "$(sed -nE 's/^postgres:([0-9]+).*/\1/p' <<< "$current")"
test "$(sql 'SELECT count(*) FROM notes')" = 1000
test "$("${compose[@]}" exec -T -e PGPASSWORD=app-secret postgres psql -h 127.0.0.1 -U app -d getafjob -Atc 'SELECT count(*) FROM notes')" = 500
"${compose[@]}" exec -T postgres test -s "/var/lib/postgresql/$(sed -nE 's/^postgres:([0-9]+).*/\1/p' <<< "$previous")/docker-before-$(sed -nE 's/^postgres:([0-9]+).*/\1/p' <<< "$current")/PG_VERSION"

dumps="$(find "$dir/dumps" -name getafjob.dump | wc -l)"
deploy/pg-upgrade.sh
test "$(find "$dir/dumps" -name getafjob.dump | wc -l)" = "$dumps"
echo "=== Postgres major upgrade rehearsal passed ==="
