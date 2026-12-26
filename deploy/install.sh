#!/usr/bin/env bash
# From a fresh Debian or Ubuntu server to a running service:
#
#   apt-get update && apt-get install -y git
#   git clone https://github.com/1xxn/getafjob /opt/getafjob && /opt/getafjob/deploy/install.sh
#
# It asks what it has to know, checks it, installs Docker and cosign, writes /etc/getafjob, starts the newest release and
# proves the backup. Every answer can come from the environment instead (see ask below, and --help). Running it again
# keeps the answers and the secrets.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: deploy/install.sh [--version <v1.2.3>] [--yes] [-- <options for deploy.sh>]

Answers from the environment: GETAFJOB_DOMAIN, GETAFJOB_ACME_EMAIL, GETAFJOB_OPERATOR_NAME, GETAFJOB_OPERATOR_ADDRESS,
GETAFJOB_OPERATOR_EMAIL, GETAFJOB_SIGNUP, SMTP_URL, GETAFJOB_MAIL_FROM, GETAFJOB_BACKUP_REPOSITORY, BACKUP_ACCESS_KEY,
BACKUP_SECRET_KEY. With --yes nothing is asked: what is missing takes its default or ends the installation.
EOF
  exit "${1:-1}"
}

version="" yes=false
while [ $# -gt 0 ]; do
  case "$1" in
    --version) version="$2"; shift ;;
    --yes) yes=true ;;
    --) shift; break ;;
    --help | -h) usage 0 ;;
    *) echo "Unknown option: $1" >&2; usage ;;
  esac
  shift
done
deploy_options=("$@")

cd "$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")/.."
ENV_NAME=production PROJECT_NAME="" STATE_DIR=""
# shellcheck source=deploy/lib.sh
. deploy/lib.sh
env_file=/etc/getafjob/getafjob.env
secrets=/etc/getafjob/secrets
load_env

export DEBIAN_FRONTEND=noninteractive
[ "$(id -u)" = 0 ] || die "run it as root"
command -v apt-get >/dev/null || die "this installer knows Debian and Ubuntu; docs/deployment.md has the single steps"
. /etc/os-release
case "$(dpkg --print-architecture)" in amd64 | arm64) ;; *) die "there are images for amd64 and arm64 only" ;; esac

# ask NAME "question" "default" [pattern] keeps an answer in the variable NAME.
ask() {
  local name="$1" question="$2" default="$3" pattern="${4:-.*}" answer="${!1:-}"
  while :; do
    if [ -z "$answer" ] && [ "$yes" != true ]; then
      read -r -p "$question${default:+ [$default]}: " answer || die "no answer"
    fi
    answer="${answer:-$default}"
    [[ "$answer" =~ ^($pattern)$ ]] && [[ "$answer" != *[\"\\\$\`]* ]] && break
    [ "$yes" != true ] || die "$name: \"$answer\" does not fit ($question)"
    echo "That does not fit."
    answer=""
  done
  export "$name=$answer"
}
# secret NAME file "question" keeps an answer that is not shown in a file of the secrets.
secret() {
  local answer="${!1:-}"
  if [ -z "$answer" ] && [ -s "$secrets/$2" ]; then return; fi
  if [ -z "$answer" ] && [ "$yes" != true ]; then
    read -r -s -p "$3: " answer || true
    echo
  fi
  printf '%s' "$answer" >"$secrets/$2"
}
confirm() {
  [ "$yes" = true ] && return 0
  local answer
  read -r -p "$1 [y/N]: " answer
  [[ "$answer" =~ ^[yYjJ] ]]
}

say "checking the server"
memory=$(($(awk '/MemTotal/ { print $2 }' /proc/meminfo) / 1024))
disk=$(($(df -Pk /var/lib | awk 'NR == 2 { print $4 }') / 1024 / 1024))
[ "$memory" -ge 3500 ] || die "$memory MB of memory; the browsers need a server with 4 GB, better 8"
[ "$memory" -ge 7500 ] || warn "$memory MB of memory are enough to begin with; with many applications a day take 8 GB"
[ "$disk" -ge 15 ] || die "$disk GB of disk are free; 15 GB are the least, 40 GB are comfortable"
if [ ! -e "$env_file" ]; then
  apt-get install -y -qq iproute2 >/dev/null
  for port in 80 443; do
    [ -z "$(ss -Hltn "sport = :$port")" ] || die "port $port is taken: $(ss -Hltnp "sport = :$port" | awk '{ print $NF }')"
  done
fi

host='[a-z0-9]([a-z0-9.-]*[a-z0-9])?'
mail='[^@ ]+@[^@ ]+\.[^@ ]+'
echo
echo "Where is it, and who runs it? Name, address and mail are shown in the imprint."
ask GETAFJOB_DOMAIN "Domain, such as jobs.example.org" "" "$host"
if [ "$GETAFJOB_DOMAIN" = localhost ]; then
  export GETAFJOB_TLS_MODE=internal
else
  here="$(ip -o addr show scope global | awk '{ sub("/.*", "", $4); print $4 }')"
  there="$(getent ahosts "$GETAFJOB_DOMAIN" | awk '{ print $1 }' | sort -u || true)"
  ours="$(tr '\n' ' ' <<<"$here")"
  if [ -z "$there" ]; then
    die "$GETAFJOB_DOMAIN has no address yet. Add an A record (and AAAA) for this server ($ours), wait some minutes, start again"
  fi
  if ! grep -qxF -f <(echo "$here") <(echo "$there"); then
    warn "$GETAFJOB_DOMAIN points to $(tr '\n' ' ' <<<"$there"), this server has $ours"
    confirm "Is there a router in front that passes the ports 80 and 443 on?" || die "correct the DNS record first; without it there is no certificate"
  fi
fi
ask GETAFJOB_OPERATOR_NAME "Your name or company" "" ".+"
ask GETAFJOB_OPERATOR_ADDRESS "Postal address, lines separated by ;" "" ".+"
ask GETAFJOB_OPERATOR_EMAIL "Mail address for users, also the first account" "" "$mail"
ask GETAFJOB_ACME_EMAIL "Mail address for the certificate authority" "$GETAFJOB_OPERATOR_EMAIL" "$mail"
ask GETAFJOB_SIGNUP "Who may sign up: closed, waitlist or open" waitlist "closed|waitlist|open"

install -d -m 0700 "$secrets"
install -d -m 0755 /var/lib/getafjob/deploy
echo
echo "How does it send mail? Such as smtps://user:password@mail.example.org:465 (special characters of the password %-encoded)."
secret SMTP_URL smtp_url "Mail server"
if [[ "$(cat "$secrets/smtp_url")" =~ ^smtps?://([^@]*@)?([^:/@]+):([0-9]+)$ ]]; then
  timeout 8 bash -c "exec 3<>/dev/tcp/${BASH_REMATCH[2]}/${BASH_REMATCH[3]}" 2>/dev/null ||
    die "${BASH_REMATCH[2]} does not answer on port ${BASH_REMATCH[3]}. Many providers block 25 and 465 for new servers; try 587, or ask them"
elif [ "$GETAFJOB_DOMAIN" != localhost ]; then
  rm -f "$secrets/smtp_url"
  die "the mail server must look like smtps://user:password@host:465 or smtp://user:password@host:587; without it nobody can sign in"
fi
ask GETAFJOB_MAIL_FROM "Sender of the mails" "getafjob@$GETAFJOB_DOMAIN" "$mail|[^@ ]+@localhost"

echo
echo "Where do the backups go? They are encrypted here before they leave. Not on this server: a backup is for its loss."
echo "  S3:   s3:https://<host>/<bucket>            (Hetzner, Backblaze, Cloudflare R2, AWS, Garage, ...)"
echo "  SSH:  sftp://<user>@<host>:<port>/<path>    (Hetzner Storage Box, a NAS, another server)"
ask GETAFJOB_BACKUP_REPOSITORY "Place for backups" "" "(s3|sftp|rest):.+|/.+"
case "$GETAFJOB_BACKUP_REPOSITORY" in
  s3:*)
    secret BACKUP_ACCESS_KEY backup_access_key "Access key"
    secret BACKUP_SECRET_KEY backup_secret_key "Secret key"
    ;;
  sftp:*)
    target="${GETAFJOB_BACKUP_REPOSITORY#sftp:}"
    target="${target#//}"
    target="${target%%/*}"
    port=22
    [[ "$target" =~ :([0-9]+)$ ]] && port="${BASH_REMATCH[1]}" && target="${target%:*}"
    apt-get install -y -qq openssh-client >/dev/null
    if [ ! -s "$secrets/backup_ssh_key" ]; then
      rm -f "$secrets/backup_ssh_key"
      ssh-keygen -q -t ed25519 -N "" -C "getafjob backup" -f "$secrets/backup_ssh_key"
      mv "$secrets/backup_ssh_key.pub" /etc/getafjob/backup_ssh_key.pub
    fi
    ssh-keyscan -p "$port" "${target#*@}" 2>/dev/null >"$secrets/backup_known_hosts"
    [ -s "$secrets/backup_known_hosts" ] || die "${target#*@} does not answer on port $port"
    echo "The server there has these keys; compare them with what your provider shows:"
    ssh-keygen -lf "$secrets/backup_known_hosts"
    echo "Allow this key there for $target (authorized_keys):"
    cat /etc/getafjob/backup_ssh_key.pub
    confirm "Are the keys right, and is the key allowed?" || die "start again when they are"
    ;;
  /*) GETAFJOB_BACKUP_LOCAL=true ;;
esac

say "installing Docker and cosign"
if ! docker compose version >/dev/null 2>&1; then
  apt-get update -qq
  apt-get install -y -qq ca-certificates curl git >/dev/null
  install -d -m 0755 /etc/apt/keyrings
  curl -fsSL "https://download.docker.com/linux/$ID/gpg" -o /etc/apt/keyrings/docker.asc
  echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/$ID ${UBUNTU_CODENAME:-$VERSION_CODENAME} stable" \
    >/etc/apt/sources.list.d/docker.list
  apt-get update -qq
  apt-get install -y -qq docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin >/dev/null
fi
for _ in $(seq 30); do docker info >/dev/null 2>&1 && break; sleep 1; done
docker info >/dev/null 2>&1 || die "Docker does not run: systemctl status docker"
if ! command -v cosign >/dev/null; then
  arch="$(dpkg --print-architecture)"
  declare -A sums=(
    [amd64]=51c91de4d1a42872db0067b48518175e8cb08f6c1d53c21bdc8cb1c552f53afe
    [arm64]=c84ae4e7cf6e53144927a255cc74f160d737d916332d2e78eec681ec33b90977
  )
  file="$(mktemp)"
  curl -fsSL "https://github.com/sigstore/cosign/releases/download/v3.1.7/cosign-linux-$arch" -o "$file"
  echo "${sums[$arch]}  $file" | sha256sum --check --quiet || die "cosign is not the file it should be"
  install -m 0755 "$file" /usr/local/bin/cosign
  rm -f "$file"
fi

say "writing $env_file"
settings="GETAFJOB_DOMAIN GETAFJOB_TLS_MODE GETAFJOB_ACME_EMAIL GETAFJOB_OPERATOR_NAME GETAFJOB_OPERATOR_ADDRESS
  GETAFJOB_OPERATOR_EMAIL GETAFJOB_SIGNUP GETAFJOB_MAIL_FROM GETAFJOB_BACKUP_REPOSITORY GETAFJOB_BACKUP_LOCAL
  GETAFJOB_ALERTMANAGER_CONFIG GETAFJOB_ALERTMANAGER_PASSWORD"
# Alerts reach the operator by mail over the same server, sent by a program that runs when getafjob does not.
if [[ "$(cat "$secrets/smtp_url")" =~ ^(smtps?)://([^:]*):([^@]*)@([^:/@]+):([0-9]+)$ ]]; then
  GETAFJOB_ALERTMANAGER_CONFIG=/etc/getafjob/alertmanager.yaml
  GETAFJOB_ALERTMANAGER_PASSWORD="$secrets/alert_password"
  decode() { printf '%b' "${1//%/\\x}"; }
  decode "${BASH_REMATCH[3]}" >"$GETAFJOB_ALERTMANAGER_PASSWORD"
  user="$(decode "${BASH_REMATCH[2]}")"
  if [ ! -e "$GETAFJOB_ALERTMANAGER_CONFIG" ]; then
    cat >"$GETAFJOB_ALERTMANAGER_CONFIG" <<EOF
# Who gets the alerts; see deploy/observability/alertmanager.yaml.
global:
  smtp_smarthost: "${BASH_REMATCH[4]}:${BASH_REMATCH[5]}"
  smtp_from: "$GETAFJOB_MAIL_FROM"
  smtp_auth_username: "${user//\"/}"
  smtp_auth_password_file: /etc/alertmanager/password
route:
  receiver: operator
  group_by: [alertname]
  group_wait: 1m
  group_interval: 10m
  repeat_interval: 12h
receivers:
  - name: operator
    email_configs:
      - to: "$GETAFJOB_OPERATOR_EMAIL"
EOF
  fi
  chmod 0644 "$GETAFJOB_ALERTMANAGER_CONFIG"
fi
{
  [ -e "$env_file" ] || echo "# Settings of this instance, one NAME=value a line; docs/configuration.md has all of them."
  [ -e "$env_file" ] && grep -vE "^($(echo $settings | tr ' ' '|'))=" "$env_file"
  for name in $settings; do
    [ -z "${!name:-}" ] || printf '%s="%s"\n' "$name" "${!name}"
  done
} >"$env_file.new"
mv "$env_file.new" "$env_file"
ln -sf "$PWD/deploy/getafjob" /usr/local/bin/getafjob

[ -n "$version" ] || version="$(git ls-remote --tags --refs origin 'v*' | sed 's|.*/||' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | sort -V | tail -n1)"
[ -n "$version" ] || die "there is no release to install; name a version with --version"
if [ "${#deploy_options[@]}" -eq 0 ]; then deploy_options=(--sync); fi
if ! deploy/deploy.sh "${deploy_options[@]}" "$version"; then
  if [ "$(cat /proc/sys/kernel/apparmor_restrict_unprivileged_userns 2>/dev/null)" = 1 ]; then
    echo "This Ubuntu forbids programs to make user namespaces, and the browsers need them for their own sandbox."
    confirm "Allow them on this server (kernel.apparmor_restrict_unprivileged_userns=0) and try again?" || exit 1
    echo "kernel.apparmor_restrict_unprivileged_userns=0" >/etc/sysctl.d/60-getafjob.conf
    sysctl -q -p /etc/sysctl.d/60-getafjob.conf
    deploy/deploy.sh "${deploy_options[@]}" "$version"
  else
    exit 1
  fi
fi

say "making the first backup and restoring it for a test"
getafjob backup || die "the backup does not work yet; correct $env_file or $secrets and run: getafjob backup"
getafjob backup check || die "the backup cannot be restored; look above"

say "your account"
getafjob admin invite -email "$GETAFJOB_OPERATOR_EMAIL" -role owner
cat <<EOF

getafjob runs at https://$GETAFJOB_DOMAIN. Open the link above and add a passkey.

KEEP THESE TWO IN ANOTHER PLACE, such as your password manager. Without them no backup can be read:
  $secrets/master_key
  $secrets/backup_password

  getafjob status      how it does
  getafjob update      the newest release
  docs/operations.md   the handbook
EOF
