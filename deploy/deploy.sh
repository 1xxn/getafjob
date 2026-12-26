#!/usr/bin/env bash
# Puts a version into service, or goes back to the one before. Users keep the site: applications that are being sent
# finish first, requests wait for the few seconds in which serve is replaced, open pages connect again on their own. When
# the new version does not get healthy, the old one comes back by itself.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage:
  deploy/deploy.sh [OPTIONS] <VERSION>
  deploy/deploy.sh rollback [OPTIONS] [VERSION]

Options:
  --env <staging|production>  Instance (default: production, or $GETAFJOB_ENV); its settings are in
                              /etc/getafjob/getafjob.env or /etc/getafjob/staging/getafjob.env
  --project <name>            Compose project (default: getafjob or getafjob-staging)
  --domain <host>             Domain (default: $GETAFJOB_DOMAIN)
  --secrets-dir <dir>         Secrets (default: /etc/getafjob[/staging]/secrets or deploy/secrets)
  --state-dir <dir>           Where the running version is noted (default: /var/lib/getafjob/deploy or deploy/.state)
  --files <compose-files>     Compose files (default: "-f deploy/compose.yaml -f deploy/compose.prod.yaml")
  --health-path <path>        Path that must answer 200 (default: /healthz)
  --timeout <seconds>         How long the new version may take to get healthy (default: 180)
  --sync                      Check out the files of the version from git first (servers do, a workplace does not)
  --skip-pull                 Do not pull images
  --skip-cosign               Do not check the signatures of the images
  --smoke                     Run deploy/smoke.sh at the end
  --help                      This text
EOF
  exit "${1:-1}"
}

args=("$@")
ACTION=deploy
TARGET=""
ENV_NAME="${GETAFJOB_ENV:-production}"
HEALTH_PATH=/healthz
TIMEOUT=180
SYNC=false PULL=true COSIGN=true SMOKE=false
PROJECT_NAME="" STATE_DIR=""
if [ "${1:-}" = rollback ]; then
  ACTION=rollback
  shift
fi
while [ $# -gt 0 ]; do
  case "$1" in
    --env) ENV_NAME="$2"; shift ;;
    --project) PROJECT_NAME="$2"; shift ;;
    --domain) export GETAFJOB_DOMAIN="$2"; shift ;;
    --secrets-dir) export GETAFJOB_SECRETS_DIR="$2"; shift ;;
    --state-dir) STATE_DIR="$2"; shift ;;
    --files) export COMPOSE_FILES="$2"; shift ;;
    --health-path) HEALTH_PATH="$2"; shift ;;
    --timeout) TIMEOUT="$2"; shift ;;
    --sync) SYNC=true ;;
    --skip-pull) PULL=false ;;
    --skip-cosign) COSIGN=false ;;
    --smoke) SMOKE=true ;;
    --help | -h) usage 0 ;;
    -*) echo "Unknown option: $1" >&2; usage ;;
    *) [ -z "$TARGET" ] || usage; TARGET="$1" ;;
  esac
  shift
done

cd "$(dirname "${BASH_SOURCE[0]}")/.."
self="$PWD/deploy/deploy.sh"
# shellcheck source=deploy/lib.sh
. deploy/lib.sh
load_env
resolve_instance

resolve_state

if [ -z "${GETAFJOB_DEPLOY_LOCKED:-}" ] && command -v flock >/dev/null; then
  export GETAFJOB_DEPLOY_LOCKED=1
  exec flock -n -E 75 "$state.lock" "$self" "${args[@]}"
fi

running() { docker inspect --format '{{.Config.Image}}' "${PROJECT_NAME}-serve-1" 2>/dev/null | sed 's/.*://' || true; }
[ -n "$CURRENT" ] || CURRENT="$(running)"
[ "$ACTION" = rollback ] || TARGET="${TARGET:-${GETAFJOB_VERSION:-}}"
if [ "$ACTION" = rollback ] && [ -z "$TARGET" ]; then
  TARGET="$(cat "$state.previous" 2>/dev/null || true)"
  [ -n "$TARGET" ] || die "no version before ${CURRENT:-this one} is noted; name one: deploy/rollback.sh <version>"
fi
[ -n "$TARGET" ] || usage
export GETAFJOB_VERSION="$TARGET"

# files_of checks out the deploy files that belong to a version (a tag, or sha-<commit> of the images of main).
files_of() {
  local ref="${1#sha-}"
  git fetch --quiet --tags origin && git checkout --quiet --detach "$ref"
}
if [ "$SYNC" = true ] && [ -z "${GETAFJOB_FILES_FROM:-}" ]; then
  GETAFJOB_FILES_FROM="$(git rev-parse HEAD)"
  export GETAFJOB_FILES_FROM
  files_of "$TARGET" || die "no files for $TARGET in git"
  exec "$self" "${args[@]}" # this script may have changed, too
fi

echo "getafjob $ACTION: ${CURRENT:-nothing} -> $TARGET ($ENV_NAME, project $PROJECT_NAME, https://$GETAFJOB_DOMAIN:$GETAFJOB_HTTPS_PORT)"

# Everything that can go wrong without touching the running version comes first.
ensure_secrets
"${compose[@]}" config --quiet || die "the settings are not complete (see above); nothing was changed"
if [ "$PULL" = true ]; then
  say "pulling images"
  "${compose[@]}" pull --quiet --ignore-buildable || die "images of $TARGET not pulled; nothing was changed"
fi
if [ "$COSIGN" = true ] && [ "$ENV_NAME" = production ]; then
  command -v cosign >/dev/null || die "cosign is missing, and production runs signed images only (docs/deployment.md; --skip-cosign for your own images)"
  while read -r image; do
    [[ "$image" == ghcr.io/1xxn/getafjob* ]] || continue
    cosign verify "$image" --certificate-identity-regexp '^https://github\.com/1xxn/getafjob/\.github/workflows/' \
      --certificate-oidc-issuer https://token.actions.githubusercontent.com >/dev/null 2>&1 ||
      die "the signature of $image is not valid; nothing was changed"
    echo "    signature valid: $image"
  done < <("${compose[@]}" config --images | sort -u)
fi
"${compose[@]}" run --rm --no-deps -T serve admin check-config || die "$TARGET does not start with these settings (see above); nothing was changed"

# start replaces the containers with the version in GETAFJOB_VERSION.
start() {
  # The runner first, while serve still takes its results: a form that is being sent is finished (stop_grace_period).
  "${compose[@]}" stop runner >/dev/null 2>&1 || true
  # Then serve alone, so that the gap is only its own restart; Caddy holds requests meanwhile (caddy/Caddyfile).
  if [ -n "$(running)" ]; then "${compose[@]}" up -d --no-deps serve || return 1; fi
  "${compose[@]}" up -d --remove-orphans --wait --wait-timeout "$TIMEOUT" || return 1
  "${compose[@]}" exec -T caddy caddy reload --config /etc/caddy/Caddyfile >/dev/null 2>&1 || warn "Caddy did not reload its configuration"
}

healthy() {
  local until=$((SECONDS + TIMEOUT))
  while [ "$SECONDS" -lt "$until" ]; do
    answers "$1" >/dev/null 2>&1 && return 0
    sleep 1
  done
  return 1
}

go_back() {
  echo "$TARGET FAILED: $1" >&2
  "${compose[@]}" ps --all --format '{{.Service}}: {{.Status}}' >&2 || true
  "${compose[@]}" logs --no-color --tail 40 serve worker >"$state.failed.log" 2>&1 || true
  echo "The last lines of its log are in $state.failed.log" >&2
  if [ -z "$CURRENT" ] || [ "$CURRENT" = "$TARGET" ]; then
    echo "There is no other version to go back to." >&2
    exit 1
  fi
  say "going back to $CURRENT" >&2
  export GETAFJOB_VERSION="$CURRENT"
  if [ -n "${GETAFJOB_FILES_FROM:-}" ]; then git checkout --quiet --detach "$GETAFJOB_FILES_FROM" || true; fi
  if start && healthy /healthz; then
    echo "$CURRENT runs again." >&2
    exit 1
  fi
  echo "$CURRENT DOES NOT START EITHER. See docs/operations.md, \"The site is down\"." >&2
  exit 2
}

deploy/pg-upgrade.sh
if [ -n "$("${compose[@]}" ps -q --status running backup 2>/dev/null)" ]; then
  say "securing the latest changes of the database"
  "${compose[@]}" exec -T backup getafjob backup now wal || warn "the log of the database was not secured before the update"
fi
say "updating the database"
# Migrations only add; what the old version uses goes in a later release. So the old one keeps running until here.
"${compose[@]}" run --rm -T migrate || die "the database was not updated; $CURRENT keeps running"
say "replacing the services"
start || go_back "the services did not start"
healthy "$HEALTH_PATH" || go_back "https://$GETAFJOB_DOMAIN$HEALTH_PATH did not answer within $TIMEOUT s"
if [ "$SMOKE" = true ]; then
  GETAFJOB_BASE_URL="https://$GETAFJOB_DOMAIN:$GETAFJOB_HTTPS_PORT" deploy/smoke.sh || go_back "the smoke test failed"
fi

if [ -n "$CURRENT" ] && [ "$CURRENT" != "$TARGET" ]; then echo "$CURRENT" >"$state.previous"; fi
echo "$TARGET" >"$state.version"
echo "$TARGET runs."
