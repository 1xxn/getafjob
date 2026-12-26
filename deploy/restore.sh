#!/usr/bin/env bash
# Brings database and files back from the backup. On a new server install the same version first (deploy/install.sh) and
# put the saved master_key and backup_password in the place of the new ones.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: deploy/restore.sh [OPTIONS]

Without options everything comes back up to the last change that was saved, at most a few minutes before the loss.

  --to <time>          The state at a time of the last seven days, such as 2026-12-24T18:30:00+01:00
  --dump <id|latest>   A nightly dump instead (backup list), up to five weeks back or from another major of Postgres;
                       accounts deleted since then are deleted again
  --down-since <time>  When the old system stopped (default: now): what was due by then may have been sent
  --env <name>         production (default) or staging
  --state-dir <dir>    As for deploy.sh
  --yes                Do not ask
EOF
  exit "${1:-1}"
}

ENV_NAME="${GETAFJOB_ENV:-production}" PROJECT_NAME="" STATE_DIR=""
to="" dump="" down="" yes=false
while [ $# -gt 0 ]; do
  case "$1" in
    --to) to="$2"; shift ;;
    --dump) dump="$2"; shift ;;
    --down-since) down="$2"; shift ;;
    --env) ENV_NAME="$2"; shift ;;
    --state-dir) STATE_DIR="$2"; shift ;;
    --yes) yes=true ;;
    --help | -h) usage 0 ;;
    *) echo "Unknown option: $1" >&2; usage ;;
  esac
  shift
done
[ -z "$to" ] || [ -z "$dump" ] || usage
[ "$dump" = latest ] && newest=true || newest=false

cd "$(dirname "${BASH_SOURCE[0]}")/.."
# shellcheck source=deploy/lib.sh
. deploy/lib.sh
load_env
resolve_instance
resolve_state
export GETAFJOB_VERSION="${GETAFJOB_VERSION:-$CURRENT}"
[ -n "$GETAFJOB_VERSION" ] || die "no version runs here; install the one the backup comes from first"
step() { "${compose[@]}" --profile restore run --rm --no-deps -T "$@"; }

say "looking into the backup"
step restore backup list | tail -n 12
if [ "$yes" != true ]; then
  [ -t 0 ] || die "this replaces the database and the files of $PROJECT_NAME; confirm with --yes"
  read -r -p "Replace the database and the files of $PROJECT_NAME? Type its name: " answer
  [ "$answer" = "$PROJECT_NAME" ] || die "nothing was changed"
fi

say "stopping the services (visitors see that getafjob is back in a moment)"
"${compose[@]}" stop runner serve worker mail reader backup >/dev/null 2>&1 || "${compose[@]}" stop runner serve worker reader backup >/dev/null
if [ -n "$dump" ]; then
  say "restoring the dump"
  "${compose[@]}" up -d --wait postgres
  if [ "$newest" = true ]; then step restore backup restore-database; else step restore backup restore-database -snapshot "$dump"; fi
else
  say "restoring the database"
  "${compose[@]}" stop postgres >/dev/null
  step --user 70:70 restore backup restore-cluster ${to:+-to "$to"}
  "${compose[@]}" up -d --wait postgres
fi
# The restored roles have the passwords of the old server; migrate sets those of the others.
"${compose[@]}" exec -T postgres sh -c \
  "echo \"ALTER ROLE getafjob PASSWORD '\$(cat /run/secrets/db_password)'\" | psql -qU getafjob -d getafjob"
say "restoring the files"
step restore backup restore-files
step migrate
say "holding back what may have been sent already"
step serve admin after-restore ${down:+-down-since "$down"}
say "starting"
"${compose[@]}" up -d --wait
cat <<'EOF'
The site is open again and sends nothing yet. Have a look at it, then let applications go out:
  getafjob sending release        (without the command: compose exec serve getafjob admin sending release)
EOF
