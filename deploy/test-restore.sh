#!/usr/bin/env bash
# Rehearsal of the backup with a stack of its own: the server is lost with all its volumes and comes back from the other
# place; then the state of a moment, then an older dump. What must not come back does not: deleted accounts, and
# applications that may have been sent.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
# shellcheck source=deploy/test-lib.sh
. deploy/test-lib.sh
export GETAFJOB_BACKUP_INTERVAL=10s
versions v-test-1
export GETAFJOB_VERSION=v-test-1

# The other place: a server for restic with a volume and a network of its own.
place="$project-place"
trap 'docker rm -fv "$place" >/dev/null 2>&1; clean_up; docker network rm "$place" >/dev/null 2>&1' EXIT
docker network create --subnet 10.213.8.0/28 "$place" >/dev/null
docker run -d --name "$place" --network "$place" -e DISABLE_AUTHENTICATION=1 \
  restic/rest-server:0.14.0@sha256:d2aff06f47eb38637dff580c3e6bce4af98f386c396a25d32eb6727ec96214a5 >/dev/null
cat >"$dir/place.yaml" <<EOF
services:
  backup: { networks: [place] }
  restore: { networks: [place] }
networks:
  place: { external: true, name: $place }
EOF
export COMPOSE_FILES="$COMPOSE_FILES -f $dir/place.yaml"
stack+=(-f "$dir/place.yaml")
export GETAFJOB_BACKUP_REPOSITORY="rest:http://$place:8000/getafjob"
unset GETAFJOB_BACKUP_LOCAL

sql() { "${stack[@]}" exec -T postgres psql -qAt -U getafjob -d getafjob -v ON_ERROR_STOP=1 -c "$1"; }
is() { [ "$2" = "$3" ] && ok "$1" || fail "$1: $2, want $3"; }
app() { "${stack[@]}" exec -T serve /usr/local/bin/getafjob "$@"; }
backup() { "${stack[@]}" exec -T backup getafjob backup "$@"; }
file() { docker run --rm -v "${project}_blobs:/blobs" --entrypoint sh getafjob-backup:v-test-1 -c "$1"; }

echo "--- a stack with data and its first backup"
deploy/deploy.sh --skip-pull --skip-cosign --state-dir "$dir/state" v-test-1 >"$dir/log" 2>&1 || { tail -20 "$dir/log"; fail "no stack"; }
app admin demo -jobs 20 >/dev/null
file "mkdir -p /blobs/test && echo canary >/blobs/test/canary"
for _ in $(seq 60); do [ -n "$(sql "SELECT 1 FROM backups WHERE kind = 'base' AND error = ''")" ] && break; sleep 2; done
backup now
backup now check
app admin status || true

echo "--- changes after the backup, then the server is lost"
sql "CREATE TABLE marks (name text, at timestamptz DEFAULT now()); INSERT INTO marks (name) VALUES ('one')"
sleep 2
moment="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
sleep 2
gone="$(sql "SELECT id FROM users ORDER BY created_at LIMIT 1")"
sql "DELETE FROM users WHERE id = '$gone'; INSERT INTO marks (name) VALUES ('two')"
sql "INSERT INTO applications (user_id, job_id, state, created_at, updated_at, start_at)
  SELECT (SELECT id FROM users ORDER BY id LIMIT 1), j.id, 'queued', now(), now(), now() + CASE WHEN row_number() OVER () = 1 THEN interval '-1 minute' ELSE interval '5 hours' END
  FROM jobs j WHERE NOT EXISTS (SELECT 1 FROM applications a WHERE a.job_id = j.id) LIMIT 2"
users="$(sql "SELECT count(*) FROM users")"
backup now keys
sleep 25
backup now base # the worst moment: a new copy whose log is not saved yet
docker ps -q --filter "label=com.docker.compose.project=$project" | xargs docker kill >/dev/null
"${stack[@]}" down -v >/dev/null 2>&1 || true
ok "every volume is gone"

echo "--- back from the other place"
begin=$SECONDS
deploy/restore.sh --yes --state-dir "$dir/state" >"$dir/log" 2>&1 || { tail -30 "$dir/log"; fail "restore"; }
grep -E "restored up to|may have gone out" "$dir/log"
ok "restored in $((SECONDS - begin)) s"
is "the last change is there" "$(sql "SELECT string_agg(name, ',' ORDER BY at) FROM marks")" one,two
is "all accounts are there" "$(sql "SELECT count(*) FROM users")" "$users"
is "the files are there" "$(file "cat /blobs/test/canary")" canary
is "what was due is unclear, the rest is still planned" "$(sql "SELECT count(*) FILTER (WHERE state = 'submit_unknown') > 0, count(*) FILTER (WHERE state = 'queued') > 0 FROM applications")" "t|t"
is "sending is held" "$(sql "SELECT reason FROM sending_holds")" restore
is "the site answers" "$(curl -sk -o /dev/null -w '%{http_code}' "$base/login")" 200
app admin sending release

echo "--- the state of a moment"
deploy/restore.sh --yes --to "$moment" --state-dir "$dir/state" >"$dir/log" 2>&1 || { tail -30 "$dir/log"; fail "restore to $moment"; }
is "nothing after the moment" "$(sql "SELECT string_agg(name, ',' ORDER BY at) FROM marks")" one
is "the account that was deleted later is there" "$(sql "SELECT count(*) FROM users WHERE id = '$gone'")" 1

echo "--- a dump"
for _ in $(seq 60); do [ -n "$(sql "SELECT 1 FROM backups WHERE kind = 'base' AND error = '' AND finished_at > now() - interval '3 minutes'")" ] && break; sleep 2; done
backup now dump keys
sql "DELETE FROM users WHERE id = '$gone'"
backup now keys
deploy/restore.sh --yes --dump latest --state-dir "$dir/state" >"$dir/log" 2>&1 || { tail -30 "$dir/log"; fail "restore of a dump"; }
is "the account deleted after the dump stays deleted" "$(sql "SELECT count(*) FROM users WHERE id = '$gone'")" 0
is "the other accounts have their keys" "$(sql "SELECT count(*) > 0 FROM user_keys")" t
is "the site answers" "$(curl -sk -o /dev/null -w '%{http_code}' "$base/login")" 200
sleep 20
is "the backup goes on after a restore" "$(sql "SELECT count(*) > 0 FROM backups WHERE kind = 'wal' AND error = '' AND finished_at > now() - interval '1 minute'")" t
echo "restore rehearsal passed"
