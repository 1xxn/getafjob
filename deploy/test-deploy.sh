#!/usr/bin/env bash
# Rehearsal of deploy.sh with a stack of its own: a first installation, an update while somebody uses the site, a version
# that does not start, one that starts and does not work, settings that are wrong, and going back by hand.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
# shellcheck source=deploy/test-lib.sh
. deploy/test-lib.sh
versions v-test-1 v-test-2 v-test-3
trap clean_up EXIT
# Version 3 takes the settings, but its serve ends right after the start.
docker build -q -t getafjob:v-test-3 - >/dev/null <<EOF
FROM getafjob-backup:$tag
ENTRYPOINT ["/bin/sh", "-c", "[ \"\$1\" = serve ] && [ \$# -eq 1 ] && exit 1; exec getafjob \"\$@\"", "getafjob"]
EOF

# Applications go to the fixture site, and the runner reaches nothing else (as in compose.dev.yaml).
# The site takes six seconds for an answer to a form, so that an update always meets one that is being sent.
mkdir "$dir/fixtures"
cat >"$dir/fixtures/Caddyfile" <<'EOF'
{
	admin off
	auto_https off
}
:8080 {
	@submit method POST
	reverse_proxy @submit slow:8080
	root * /srv
	file_server
}
EOF
cat >"$dir/fixtures.yaml" <<EOF
services:
  fixtures:
    image: caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0
    command: [caddy, run, --config, /etc/caddy/Caddyfile]
    volumes:
      - ../testdata/fixtures/site:/srv:ro
      - $dir/fixtures:/etc/caddy:ro
    networks: { fixtures: { ipv4_address: 10.213.7.170 } }
  slow:
    image: getafjob-backup:$tag
    entrypoint: [nc, -lk, -p, "8080", -e, sh, -c, "sleep 6; printf 'HTTP/1.1 204 No Content\\r\\nConnection: close\\r\\n\\r\\n'"]
    networks: [fixtures]
  runner-egress:
    image: getafjob-egress:$tag
    command: ["--listen-ip=0.0.0.0", "--listen-port=4750", "--deny-range=0.0.0.0/0", "--deny-range=::/0", "--allow-address=10.213.7.170:8080"]
    networks: [runnerproxy, fixtures]
  serve:
    environment: { GETAFJOB_DEV_FIXTURE_HOST: "fixtures:8080" }
  worker:
    environment: { GETAFJOB_PACE: "false" }
  runner:
    environment: { GETAFJOB_EGRESS_PROXY: http://runner-egress:4750 }
    networks: !override [gateway, runnerproxy]
networks:
  runnerproxy: { internal: true, ipam: { config: [{ subnet: 10.213.7.176/28 }] } }
  fixtures: { internal: true, ipam: { config: [{ subnet: 10.213.7.160/28 }] } }
EOF
export COMPOSE_FILES="$COMPOSE_FILES -f $dir/fixtures.yaml"
stack+=(-f "$dir/fixtures.yaml")
sql() { GETAFJOB_VERSION=v-test-1 "${stack[@]}" exec -T postgres psql -qAt -U getafjob -d getafjob -c "$1"; }

deploy() { deploy/deploy.sh --skip-pull --skip-cosign --state-dir "$dir/state" --timeout 120 "$@"; }
runs() { docker inspect --format '{{.Config.Image}}' "$project-serve-1" | sed 's/.*://'; }
noted() { cat "$dir/state/$project.version"; }
expect() {
  [ "$(runs)" = "$1" ] && [ "$(noted)" = "$1" ] || fail "$2: $(runs) runs and $(noted) is noted, want $1"
  [ "$(curl -sk -o /dev/null -w '%{http_code}' "$base/login")" = 200 ] || fail "$2: the site does not answer"
  [ -n "$(GETAFJOB_VERSION=$1 "${stack[@]}" ps -q --status running runner)" ] || fail "$2: no runner"
  ok "$2"
}

# watch opens a page four times a second, as visitors do, and notes the answer and how long it took.
watch() {
  : >"$dir/watch"
  while :; do
    curl -sk --max-time 60 -o /dev/null -w '%{http_code} %{time_total}\n' "$base/login" >>"$dir/watch" || true
    sleep 0.25
  done &
  watcher=$!
}
watched() {
  kill "$watcher"
  wait "$watcher" 2>/dev/null || true
  watcher=""
  awk -v what="$1" '$1 != 200 { bad++ } $2 > max { max = $2 } END { printf "     %s: %d pages opened, %d failed, the slowest took %.1f s\n", what, NR, bad, max }' "$dir/watch"
}
none_failed() { ! awk '$1 != 200 { bad = 1 } END { exit bad }' "$dir/watch" && fail "a page failed during $1" || ok "no page failed during $1"; }

echo "--- first installation"
deploy v-test-1
expect v-test-1 "first installation"

for s in serve worker runner reader; do
  docker inspect --format '{{range .Mounts}}{{.Destination}} {{end}}' "$project-$s-1" | grep -q backup && fail "$s sees a secret of the backup"
done
ok "only the backup has its secrets"

echo "--- update while the site is used and applications are being sent"
GETAFJOB_VERSION=v-test-1 "${stack[@]}" exec -T serve /usr/local/bin/getafjob admin demo -jobs 0 -fresh 60 \
  -fixtures http://fixtures:8080 -autonomy autonomous >/dev/null
sql "UPDATE autonomy_settings SET daily_limit = 50" >/dev/null
GETAFJOB_VERSION=v-test-1 "${stack[@]}" exec -T serve /usr/local/bin/getafjob admin plan >/dev/null
# The pause between two applications of a user at one site is not what this is about.
hurry() { while :; do sql "UPDATE runs SET leased_at = leased_at - interval '1 hour' WHERE leased_at > now() - interval '30 minutes' AND finished_at IS NOT NULL" >/dev/null 2>&1 || true; sleep 1; done; }
hurry &
hurrying=$!
# One form asks nothing that the profile does not know: once it went through, all others get this one.
for _ in $(seq 120); do [ "$(sql "SELECT count(*) FROM applications WHERE state IN ('submitted', 'confirmed')")" -gt 0 ] && break; sleep 0.5; done
sql "UPDATE jobs SET url = (SELECT j.url FROM jobs j JOIN applications a ON a.job_id = j.id WHERE a.state IN ('submitted', 'confirmed') LIMIT 1)" >/dev/null
for _ in $(seq 120); do [ "$(sql "SELECT count(*) FROM applications WHERE state = 'submitting'")" -gt 0 ] && break; sleep 0.5; done
docker logs -f --since 1s "$project-runner-1" >"$dir/old-runner.log" 2>&1 &
states() { sql "SELECT string_agg(state || ' ' || n, ', ' ORDER BY state) FROM (SELECT state, count(*) n FROM applications GROUP BY 1) x"; }
echo "     applications before: $(states)"
watch
deploy v-test-2
kill "$hurrying"
echo "     applications after:  $(states)"
waited="$(sed -n 's/.*"msg":"drained, nothing is being sent".*"duration_ms":\([0-9]*\).*/\1/p' "$dir/old-runner.log")"
echo "     the old runner finished what it was sending in ${waited:-?} ms"
[ "${waited:-0}" -gt 200 ] || { tail -n 25 "$dir/old-runner.log"; sql "SELECT to_state, detail FROM application_events ORDER BY id DESC LIMIT 8"; } | cut -c1-400
[ "${waited:-0}" -gt 200 ] || fail "the update did not meet an application that was being sent, so this proved nothing"
[ "$(sql "SELECT count(*) FROM applications WHERE state = 'submit_unknown'")" = 0 ] || fail "the update cut off an application that was being sent"
ok "no application was cut off"
watched "update"
none_failed "the update"
expect v-test-2 "update"

echo "--- a version that does not start"
set +e
watch
deploy --timeout 40 v-test-3
code=$?
watched "failed update"
set -e
[ "$code" -eq 1 ] || fail "the broken version ended with $code, want 1"
expect v-test-2 "back from a version that does not start"

echo "--- a version that starts and does not work"
set +e
deploy --timeout 10 --health-path /no-such-page v-test-1
code=$?
set -e
[ "$code" -eq 1 ] || fail "the version that does not work ended with $code, want 1"
expect v-test-2 "back from a version that does not work"

echo "--- wrong settings"
before="$(docker inspect --format '{{.Id}}' "$project-serve-1")"
if GETAFJOB_PACE=perhaps deploy v-test-1; then fail "wrong settings were taken"; fi
[ "$(docker inspect --format '{{.Id}}' "$project-serve-1")" = "$before" ] || fail "wrong settings touched the running version"
expect v-test-2 "wrong settings change nothing"

echo "--- back by hand, with a database that is ahead"
"${stack[@]}" exec -T postgres psql -qU getafjob -d getafjob -c \
  "INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, true)" >/dev/null
deploy/rollback.sh --skip-pull --skip-cosign --state-dir "$dir/state"
expect v-test-1 "back by hand"
echo "deploy rehearsal passed"
