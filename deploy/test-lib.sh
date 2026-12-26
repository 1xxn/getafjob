# Shared by the rehearsals: a stack of its own from the images with the tag $GETAFJOB_TEST_TAG (default: dev).
# shellcheck shell=bash
export MSYS_NO_PATHCONV=1
tag="${GETAFJOB_TEST_TAG:-dev}"
export GETAFJOB_HTTP_PORT="${GETAFJOB_TEST_HTTP_PORT:-18080}" GETAFJOB_HTTPS_PORT="${GETAFJOB_TEST_HTTPS_PORT:-18443}"
export GETAFJOB_PROMETHEUS_PORT=19090 GETAFJOB_ALERTMANAGER_PORT=19093
export GETAFJOB_ENV_FILE=/dev/null GETAFJOB_TLS_MODE=internal GETAFJOB_DOMAIN=localhost
export GETAFJOB_PUBLIC_URL="https://localhost:$GETAFJOB_HTTPS_PORT" GETAFJOB_BACKUP_LOCAL=true
export GETAFJOB_APP_IMAGE=getafjob GETAFJOB_RUNNER_IMAGE=getafjob-runner GETAFJOB_EGRESS_IMAGE=getafjob-egress
export GETAFJOB_BACKUP_IMAGE=getafjob-backup
export GETAFJOB_CRAWL_INTERVAL=0 GETAFJOB_WATCH_INTERVAL=0
project="${GETAFJOB_TEST_PROJECT:-getafjob-rehearsal}"
export COMPOSE_PROJECT_NAME="$project"
base="https://localhost:$GETAFJOB_HTTPS_PORT"
dir="$(mktemp -d)"
command -v cygpath >/dev/null && dir="$(cygpath -m "$dir")"
export GETAFJOB_SECRETS_DIR="$dir/secrets"
images=(getafjob getafjob-runner getafjob-egress getafjob-backup)

# Small networks with addresses of their own: Docker's pool holds about 30, and a stack has a dozen.
{
  echo "networks:"
  n=0
  for net in internet edge backend gateway proxy devtools mailin observability readers readerproxy; do
    echo "  $net: { ipam: { config: [{ subnet: 10.213.7.$n/28 }] } }"
    n=$((n + 16))
  done
} >"$dir/networks.yaml"
export COMPOSE_FILES="-f deploy/compose.yaml -f deploy/compose.prod.yaml -f $dir/networks.yaml"
stack=(docker compose -f deploy/compose.yaml -f deploy/compose.prod.yaml -f "$dir/networks.yaml")

# versions tags the images as the named versions; clean_up removes them with the stack.
versions() {
  local i v
  for v in "$@"; do
    for i in "${images[@]}"; do docker tag "$i:$tag" "$i:$v"; done
  done
  tagged=("$@")
}
clean_up() {
  local i v
  [ -n "${watcher:-}" ] && kill "$watcher" 2>/dev/null
  GETAFJOB_VERSION="${tagged[0]}" "${stack[@]}" --profile restore down -v --remove-orphans >/dev/null 2>&1
  for v in "${tagged[@]}"; do
    for i in "${images[@]}"; do docker rmi "$i:$v" >/dev/null 2>&1; done
  done
  rm -rf "$dir"
}
fail() { echo "FAIL $*" >&2; exit 1; }
ok() { echo "ok   $*"; }
