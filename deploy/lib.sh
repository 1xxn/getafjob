# Shared by deploy.sh, restore.sh, install.sh and the command getafjob: settings of the instance, secrets, compose.
# shellcheck shell=bash
# Source it from the root of the checkout, after ENV_NAME is set (production or staging).

export MSYS_NO_PATHCONV=1

say() { echo "==> $*"; }
warn() { echo "WARNING: $*" >&2; }
die() {
  echo "ERROR: $*" >&2
  exit 1
}

# load_env reads the instance's settings (NAME=value lines); what the caller's environment sets wins.
load_env() {
  local file="${GETAFJOB_ENV_FILE:-/etc/getafjob$([ "$ENV_NAME" = staging ] && echo /staging)/getafjob.env}" line name
  [ -r "$file" ] || return 0
  while IFS= read -r line || [ -n "$line" ]; do
    [[ "$line" =~ ^[A-Z][A-Z0-9_]*= ]] || continue
    name="${line%%=*}"
    [ -n "${!name+set}" ] && continue
    line="${line#*=}"
    if [[ "$line" == \"*\" ]]; then line="${line:1:${#line}-2}"; fi
    export "$name=$line"
  done <"$file"
}

# resolve_instance sets project, ports, secrets and the compose command from ENV_NAME and the settings.
resolve_instance() {
  local suffix=""
  [ "$ENV_NAME" = staging ] && suffix="-staging"
  PROJECT_NAME="${PROJECT_NAME:-${COMPOSE_PROJECT_NAME:-getafjob$suffix}}"
  export COMPOSE_PROJECT_NAME="$PROJECT_NAME"
  export GETAFJOB_DOMAIN="${GETAFJOB_DOMAIN:-localhost}"
  if [ "$ENV_NAME" = staging ]; then
    export GETAFJOB_HTTP_PORT="${GETAFJOB_HTTP_PORT:-8080}" GETAFJOB_HTTPS_PORT="${GETAFJOB_HTTPS_PORT:-8443}"
    export GETAFJOB_PROMETHEUS_PORT="${GETAFJOB_PROMETHEUS_PORT:-9190}" GETAFJOB_ALERTMANAGER_PORT="${GETAFJOB_ALERTMANAGER_PORT:-9193}"
    # staging tries the optional features (ADR 0034)
    export GETAFJOB_EXTENSION_ENABLED="${GETAFJOB_EXTENSION_ENABLED:-true}"
    export GETAFJOB_HOME_RUNNER_ENABLED="${GETAFJOB_HOME_RUNNER_ENABLED:-true}"
    export GETAFJOB_NTFY_ENABLED="${GETAFJOB_NTFY_ENABLED:-true}"
    export GETAFJOB_MAILBOX_ENABLED="${GETAFJOB_MAILBOX_ENABLED:-true}"
  else
    export GETAFJOB_HTTP_PORT="${GETAFJOB_HTTP_PORT:-80}" GETAFJOB_HTTPS_PORT="${GETAFJOB_HTTPS_PORT:-443}"
  fi
  if [ -z "${GETAFJOB_SECRETS_DIR:-}" ]; then
    GETAFJOB_SECRETS_DIR=./secrets
    [ -d /etc/getafjob/secrets ] && GETAFJOB_SECRETS_DIR=/etc/getafjob/secrets
    [ "$ENV_NAME" = staging ] && [ -d /etc/getafjob/staging/secrets ] && GETAFJOB_SECRETS_DIR=/etc/getafjob/staging/secrets
  fi
  # Compose reads a relative directory from the place of compose.yaml.
  [[ "$GETAFJOB_SECRETS_DIR" == deploy/* ]] && GETAFJOB_SECRETS_DIR="./${GETAFJOB_SECRETS_DIR#deploy/}"
  export GETAFJOB_SECRETS_DIR
  COMPOSE_FILES="${COMPOSE_FILES:--f deploy/compose.yaml -f deploy/compose.prod.yaml}"
  export COMPOSE_FILES
  local files
  read -r -a files <<<"$COMPOSE_FILES"
  compose=(docker compose "${files[@]}" -p "$PROJECT_NAME")
}

# resolve_state sets the prefix of the files that note which version runs, and the version when the caller named none.
resolve_state() {
  STATE_DIR="${STATE_DIR:-${GETAFJOB_STATE_DIR:-}}"
  if [ -z "$STATE_DIR" ]; then
    STATE_DIR=deploy/.state
    { [ -w /var/lib/getafjob ] || [ -w /var/lib ]; } 2>/dev/null && STATE_DIR=/var/lib/getafjob/deploy
  fi
  mkdir -p "$STATE_DIR"
  state="$STATE_DIR/$PROJECT_NAME"
  CURRENT="$(cat "$state.version" 2>/dev/null || true)"
}

secrets_dir() {
  case "$GETAFJOB_SECRETS_DIR" in
    /* | [A-Za-z]:*) echo "$GETAFJOB_SECRETS_DIR" ;;
    *) echo "deploy/${GETAFJOB_SECRETS_DIR#./}" ;;
  esac
}

random_secret() { head -c 32 /dev/urandom | base64 | tr '+/' '-_' | tr -d '=\n'; }

# ensure_secrets makes the secrets this version needs and an older one did not have. Compose mounts the files with the
# mode of the host and the services run as other users, so the files are readable and the directory is not.
ensure_secrets() {
  local dir name
  dir="$(secrets_dir)"
  mkdir -p "$dir"
  for name in db_password db_app_password db_backup_password master_key runner_secret reader_secret backup_password; do
    [ -s "$dir/$name" ] && continue
    # A new key beside existing data would lock everybody out of it.
    if [ "$name" = master_key ] && docker volume inspect "${PROJECT_NAME}_pgdata" >/dev/null 2>&1; then
      die "$dir/master_key is missing, but there is a database. Put the key back; without it nothing in it can be read."
    fi
    random_secret >"$dir/$name"
    say "made the secret $name"
    [ "$name" = backup_password ] && warn "keep a copy of $dir/backup_password and $dir/master_key in another place: without them no backup can be read"
  done
  for name in smtp_url backup_access_key backup_secret_key backup_ssh_key backup_known_hosts; do
    [ -e "$dir/$name" ] || : >"$dir/$name"
  done
  if [[ "$dir" == /etc/* ]]; then
    chmod 0700 "$dir"
    find "$dir" -maxdepth 1 -type f -exec chmod 0444 {} +
  fi
}

# answers opens a path of the site on this machine, whatever the DNS says.
answers() {
  curl -fsSk --connect-timeout 3 --max-time 10 --resolve "$GETAFJOB_DOMAIN:$GETAFJOB_HTTPS_PORT:127.0.0.1" \
    "https://$GETAFJOB_DOMAIN:$GETAFJOB_HTTPS_PORT$1"
}
