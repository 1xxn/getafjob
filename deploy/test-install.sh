#!/usr/bin/env bash
# Rehearsal of install.sh on a fresh Debian: a container with a Docker of its own (it needs --privileged), local
# certificate, a mail catcher as the mail server and a restic server as the place for backups. What it cannot show:
# real DNS, a certificate from Let's Encrypt, systemd, AppArmor.
#
# It uses the images getafjob:$GETAFJOB_TEST_TAG and the others with this tag (default: dev).
set -euo pipefail
export MSYS_NO_PATHCONV=1
cd "$(dirname "${BASH_SOURCE[0]}")/.."
tag="${GETAFJOB_TEST_TAG:-dev}"
name="${GETAFJOB_TEST_PROJECT:-getafjob-rehearsal}-server"
debian="${GETAFJOB_TEST_SYSTEM:-debian:13}"
root="$PWD"
command -v cygpath >/dev/null && root="$(cygpath -m "$PWD")"
trap 'docker rm -fv "$name" "$name-mail" "$name-place" >/dev/null 2>&1; docker network rm "$name" >/dev/null 2>&1' EXIT
fail() { echo "FAIL $*" >&2; exit 1; }
ok() { echo "ok   $*"; }
server() { docker exec -i "$name" "$@"; }

docker network create --subnet 10.213.9.0/28 "$name" >/dev/null
docker run -d --name "$name-mail" --network "$name" --network-alias mail.test \
  axllent/mailpit:v1.35.1@sha256:1f1a10999bb1ff72519f4d2693b1e08d878dd90f3beeb6abb5ecf1889f960721 >/dev/null
docker run -d --name "$name-place" --network "$name" --network-alias place.test -e DISABLE_AUTHENTICATION=1 \
  restic/rest-server:0.14.0@sha256:d2aff06f47eb38637dff580c3e6bce4af98f386c396a25d32eb6727ec96214a5 >/dev/null
# Docker's service is started by systemd on a server; here a loop does it once the installer brought the program. The
# first lines let the containers in this container have groups of their own (from docker:dind).
docker run -d --name "$name" --privileged --network "$name" -v /var/lib/docker -v "$root:/src:ro" "$debian" \
  sh -c 'mkdir /sys/fs/cgroup/init && xargs -rn1 < /sys/fs/cgroup/cgroup.procs > /sys/fs/cgroup/init/cgroup.procs 2>/dev/null; \
    sed -e "s/ / +/g" -e "s/^/+/" < /sys/fs/cgroup/cgroup.controllers > /sys/fs/cgroup/cgroup.subtree_control; while :; do docker compose version && dockerd --default-address-pool base=10.214.0.0/16,size=24; sleep 1; done >/var/log/dockerd 2>&1' >/dev/null
server env DEBIAN_FRONTEND=noninteractive sh -c 'apt-get update -qq && apt-get install -y -qq git >/dev/null && cp -r /src /opt/getafjob && rm -rf /opt/getafjob/deploy/secrets /opt/getafjob/deploy/.state'
answers=(-e GETAFJOB_DOMAIN=localhost -e "GETAFJOB_OPERATOR_NAME=Muster GmbH" -e "GETAFJOB_OPERATOR_ADDRESS=Musterweg 1; 12345 Musterstadt"
  -e GETAFJOB_OPERATOR_EMAIL=max@example.org -e SMTP_URL=smtp+insecure://mail.test:1025 -e GETAFJOB_BACKUP_REPOSITORY=rest:http://place.test:8000/getafjob
  -e GETAFJOB_APP_IMAGE=getafjob -e GETAFJOB_RUNNER_IMAGE=getafjob-runner -e GETAFJOB_EGRESS_IMAGE=getafjob-egress -e GETAFJOB_BACKUP_IMAGE=getafjob-backup)
install() { docker exec "${answers[@]}" "$@" "$name" /opt/getafjob/deploy/install.sh --yes --version "$tag" -- --skip-pull --skip-cosign; }

echo "--- answers that cannot work"
refused() {
  local said
  if said="$(install -e "$2" 2>&1)"; then fail "$1 was taken"; fi
  grep -q "$3" <<<"$said" || fail "$1: $said"
  ok "$1 is refused"
}
refused "a domain without DNS" GETAFJOB_DOMAIN=nobody.invalid "has no address yet"
refused "a place that is none" GETAFJOB_BACKUP_REPOSITORY=somewhere "does not fit"
refused "a mail server that does not answer" SMTP_URL=smtp://user:password@mail.test:2 "does not answer on port 2"

echo "--- the first try stops, because the images are not there"
if install; then fail "installed without images"; fi
docker save "getafjob:$tag" "getafjob-runner:$tag" "getafjob-egress:$tag" "getafjob-backup:$tag" | server docker load >/dev/null
kept="$(server cat /etc/getafjob/secrets/master_key)"

echo "--- the second try"
install || { server getafjob compose ps --all; server getafjob compose logs --tail 15 serve backup runner; fail "installation"; }
[ "$(server cat /etc/getafjob/secrets/master_key)" = "$kept" ] && ok "a second run keeps the secrets" || fail "new master key"
[ "$(server curl -sk -o /dev/null -w '%{http_code}' https://localhost/login)" = 200 ] && ok "the site answers" || fail "no answer"
[ "$(server stat -c '%a %U' /etc/getafjob/secrets)" = "700 root" ] && ok "only root sees the secrets" || fail "mode of the secrets"
server getafjob status && ok "getafjob status is content" || fail "status"
echo "installation rehearsal passed"
