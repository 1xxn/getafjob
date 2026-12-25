# Production Deployment & Operations

Production runs the same container topology as local development (`deploy/compose.yaml`), layered with [deploy/compose.prod.yaml](deploy/compose.prod.yaml) to pull signed GHCR images, enable Let's Encrypt/ZeroSSL ACME via Caddy, and apply memory/PID resource limits.

## 1. Prerequisites

- Linux server with Docker Engine and Docker Compose v2.
- Public DNS `A`/`AAAA` records pointing your `GETAFJOB_DOMAIN` to the host, with TCP `80`/`443` and UDP `443` reachable.
- An outbound SMTP server (`GETAFJOB_SMTP_URL`) for invitations, recovery links, and notifications.
- *(Optional for automated CD)* GitHub Actions environment secrets (`DEPLOY_SSH_HOST`, `DEPLOY_SSH_KEY`, `DEPLOY_SSH_USER`, `DEPLOY_SSH_PORT`, `DEPLOY_SSH_KNOWN_HOSTS`) used by [.github/workflows/deploy.yml](.github/workflows/deploy.yml).

### AppArmor on Ubuntu 23.10+ / Debian

Chromium's renderer namespace sandbox needs unprivileged user namespaces. Look at [deploy/seccomp/README.md](deploy/seccomp/README.md): on hosts with AppArmor `apparmor_restrict_unprivileged_userns=1`, add an AppArmor policy permitting `userns` for the runner container or configure the host profile accordingly instead of disabling `--no-sandbox`.

## 2. Host Setup & Secrets

Keep production secrets outside the repository directory (default `/etc/getafjob/secrets`, owned by `root:root`, mode `0600`):

```bash
sudo install -d -m 0700 -o root -g root /etc/getafjob/secrets /var/lib/getafjob/deploy
```

Required secret files in `$GETAFJOB_SECRETS_DIR`:

| File | Generator / Content |
|---|---|
| `db_password` | Random string (`getafjob admin gen-secret`) for Postgres owner role `getafjob` |
| `db_app_password` | Random string (`getafjob admin gen-secret`) for RLS-restricted runtime role `getafjob_app` |
| `master_key` | 32 random base64url bytes (`getafjob admin gen-secret`) wrapping user data keys |
| `runner_secret` | >= 32 character shared secret (`getafjob admin gen-secret`) for runner-to-gateway RPC |
| `reader_secret` | >= 32 character shared secret (`getafjob admin gen-secret`) for worker-to-reader requests (ADR 0041) |
| `smtp_url` | e.g. `smtps://user:pass@smtp.example.com:465` or `smtp://user:pass@smtp.example.com:587` |
| `backup_password` | *(Optional)* Restic repository encryption password (`deploy/backup.sh`) |

Set runtime environment variables (see [docs/configuration.md](configuration.md) for every option):

```bash
export GETAFJOB_ENV=production
export GETAFJOB_VERSION=v0.1.0
export GETAFJOB_DOMAIN=jobs.example.com
export GETAFJOB_ACME_EMAIL=ops@example.com
export GETAFJOB_SECRETS_DIR=/etc/getafjob/secrets
```

## 3. Deploying & Rolling Back

[deploy/deploy.sh](deploy/deploy.sh) handles full rollouts and automatic rollback on failure:

```bash
# Deploy a tagged release (verifies GHCR cosign signatures, runs migrate, starts stack, checks /healthz)
./deploy/deploy.sh --domain jobs.example.com v0.1.0
```

What `deploy.sh` runs in sequence:
1. Records the currently running tag as the rollback target (`$STATE_DIR/<project>.previous`).
2. Pulls `ghcr.io/1xxn/getafjob`, `ghcr.io/1xxn/getafjob-runner`, and `ghcr.io/1xxn/getafjob-egress` for the target version.
3. Verifies Cosign OIDC image signatures in production (pass `--skip-cosign` only if deploying custom/unsigned images).
4. Runs `docker compose run --rm migrate` (database migrations follow expand/contract patterns).
5. Starts updated containers (`up -d --remove-orphans`) and polls `https://$GETAFJOB_DOMAIN/healthz`.
6. Rolls back automatically to the previous version if `up` or health checks time out.

Manual rollback:

```bash
./deploy/rollback.sh              # roll back to previous recorded version
./deploy/rollback.sh v0.0.9       # roll back to an explicit version
```

After initial startup, generate your first admin invitation. The worker adds the built-in employer board catalog
before its first crawl (`getafjob admin boards import` does the same by hand).

```bash
docker compose -f deploy/compose.yaml -f deploy/compose.prod.yaml exec -T serve \
  /usr/local/bin/getafjob admin invite -email you@example.com -role admin
```

### Take users without an invitation

`GETAFJOB_SIGNUP=waitlist` or `open` shows visitors the product page and lets them ask for an account by mail. Both need
an SMTP server and an operator for the imprint:

```bash
export GETAFJOB_SIGNUP=open
export GETAFJOB_OPERATOR_NAME="Muster GmbH"
export GETAFJOB_OPERATOR_ADDRESS="Musterstraße 1; 10115 Berlin; Germany"
export GETAFJOB_OPERATOR_EMAIL=kontakt@example.org
export GETAFJOB_OPERATOR_DETAILS="Amtsgericht Musterstadt, HRB 12345; VAT ID DE123456789"
export GETAFJOB_APPLICATIONS_PER_MONTH=100   # 0: no limit
```

Visitors can drop a CV before they have an account. It is kept for an hour at most, sealed with a key that only their
browser holds; nothing has to be set up for it.

Before you open it: read [Legal texts](#legal-texts), sign contracts with the companies that process data for you
(hosting, mail, backup), set up the [mail domain](#mail-domain), and keep backups in another place. `admin waitlist invite 20` lets the first twenty in, `admin user-plan` gives one user another limit.

### Legal texts

**Have them checked by a lawyer before you take users. They are templates, not legal advice, and nobody has checked them.**

Imprint, terms, privacy policy and withdrawal notice are at `/imprint`, `/terms`, `/privacy` and `/withdrawal`. They take
what is yours from the settings and leave out what is switched off:

| Placeholder | Setting |
|---|---|
| who you are, address, mail, telephone | `GETAFJOB_OPERATOR_NAME`, `_ADDRESS`, `_EMAIL`, `_PHONE` |
| register, VAT ID, supervisory authority | `GETAFJOB_OPERATOR_DETAILS` |
| companies that process data for you | `GETAFJOB_OPERATOR_PROCESSORS` |
| plans, Google, language model, application mailbox, own mailbox | shown when the feature is on |

The words are in `internal/platform/i18n/catalog/{en,de}.json` under `legal.`. After a change raise `Version` in
`internal/legal/legal.go`: it is stored with each account (audit log, `identity.terms_accepted`) and each order. Points a
lawyer should look at: whether searching jobs for a fee counts as job placement, the mandate to apply and to open
accounts in the user's name, the share kept after a withdrawal, liability, storage periods, transfers to the USA.

### Mail domain

Sign-in links, contracts and reports go out over `smtp_url` from `GETAFJOB_MAIL_FROM`. For the sender's domain set SPF
(the `include` of your mail provider), DKIM (its key) and DMARC (`v=DMARC1; p=quarantine; rua=mailto:...`), or the mails
end up as spam. Notices carry `List-Unsubscribe` with one click, as large mail providers ask for. The addresses for
applications need a domain of their own with an MX record, see
[configuration.md](configuration.md).

### Sell plans

The plans are in `internal/billing/plans.go`: name, applications in 30 days and price. A new price holds for new orders,
running contracts keep theirs. Without a Stripe key nothing of this exists.

1. In Stripe create a restricted key with write access to Customers, Checkout Sessions, Customer portal, Prices, Products,
   Subscriptions and Refunds, and read access to Invoices. Put it into `stripe_key` next to the other secrets.
2. Add a webhook for `https://<domain>/billing/webhook` with the events `checkout.session.completed`,
   `customer.subscription.updated`, `customer.subscription.deleted`, `invoice.paid` and `invoice.payment_failed`. Put its
   signing secret into `stripe_webhook_secret`.
3. In the customer portal's settings allow changing the payment method and nothing else: changing, cancelling and
   withdrawing happen in getafjob, because the law asks for its own buttons and confirmations.
4. Under Billing, let Stripe retry failed payments for 14 days or less. The plan goes on for 14 days, then getafjob ends it.
5. If you charge VAT, create an inclusive tax rate and set `GETAFJOB_STRIPE_TAX_RATE=txr_...`. Fill in your address and tax ID
   for the invoices in Stripe.
6. Set the operator variables and deploy with the overlay:

```bash
export COMPOSE_FILES="-f deploy/compose.yaml -f deploy/compose.prod.yaml -f deploy/compose.billing.yaml"
```

Use Stripe's test mode first (keys with `sk_test_` or `rk_test_`). Cancellations and withdrawals from people who are not
signed in reach you by mail and on the page Business in the admin area; carry them out there. `admin user-plan` still gives a
user another limit, and no payment changes it.

To try all of it without Stripe, start the development stack with `deploy/compose.partners.yaml`.

### Sign-in with Google

Create an OAuth client of the type web application in the Google Cloud console, with the redirect address
`https://<domain>/login/google/callback` and the scopes `openid`, `email` and `profile`. Then put its secret into
`google_client_secret`, set `GETAFJOB_GOOGLE_CLIENT_ID` and add `-f deploy/compose.google.yaml` to `COMPOSE_FILES`.

Google opens an account only for an address it runs itself (Gmail and Google Workspace); everybody else gets a link by
mail. An account with a passkey is never opened this way.

### Let Claude answer what is left

Rules answer most form questions. With an API key of the Claude API, Claude answers part of the rest for users who allow
it in their settings; [configuration.md](configuration.md) says what it gets. Put the key into `anthropic_api_key` next
to the other secrets and deploy with the overlay:

```bash
export COMPOSE_FILES="-f deploy/compose.yaml -f deploy/compose.prod.yaml -f deploy/compose.model.yaml"
```

The privacy policy names it by itself. You need a data processing agreement with Anthropic.

## 4. Backup & Restore

[deploy/backup.sh](deploy/backup.sh) and [deploy/restore.sh](deploy/restore.sh) create and restore encrypted `restic` snapshots of PostgreSQL (`pg_dump`) and the blob volume (using host `restic` if installed or the pinned `restic/restic` container):

```bash
# Local repository (default deploy/backups/restic) or remote (s3:, b2:, sftp:, rest:, azure:, gs:)
export RESTIC_REPOSITORY=s3:https://s3.example.com/getafjob-backups
export AWS_ACCESS_KEY_ID=...
export AWS_SECRET_ACCESS_KEY=...
export RESTIC_PASSWORD_FILE=/etc/getafjob/secrets/backup_password

# Create snapshot (excludes secrets by default; add --include-secrets to bundle secrets into the encrypted snapshot)
./deploy/backup.sh

# Record backup size in the UI / system status page
docker compose -f deploy/compose.yaml -f deploy/compose.prod.yaml exec -T serve \
  /usr/local/bin/getafjob admin backup-done -bytes 12345678
```

Restore latest (or specific) snapshot:

```bash
./deploy/restore.sh --snapshot latest --yes
```

Verify backup/restore end-to-end against a clean local stack with `./deploy/test-restore.sh` (`go tool task test:restore`).

### Postgres major upgrades

A new Postgres major in `deploy/compose.yaml` cannot start on the cluster of the old one. `deploy/deploy.sh` and
`go tool task dev:up` therefore run `deploy/pg-upgrade.sh` first: it stops `serve` and `worker`, dumps the old cluster
with the previous image (`GETAFJOB_PG_PREVIOUS_IMAGE`, default in the script), moves it aside to
`/var/lib/postgresql/<old>/docker-before-<new>`, restores into the new major and compares exact row counts. Dumps go
to `backups/pg-upgrade/<time>/`. On a mismatch the script stops; renaming the directory back and pinning the old image
restores the previous state. Remove the old directory once the new major runs well. When bumping a major, set the
script's default previous image to the last image of the old major. Rehearsal: `go tool task test:pg-upgrade`.

## 5. Day-2 Operations

### Master Key Rotation

`GETAFJOB_MASTER_KEY` wraps per-user AES-256-GCM data encryption keys in PostgreSQL (`user_keys`). Rotating it re-wraps only the data keys without touching encrypted blobs or database rows:

1. Generate a new key:
   ```bash
   docker compose -f deploy/compose.yaml -f deploy/compose.prod.yaml exec -T serve /usr/local/bin/getafjob admin gen-secret
   ```
2. Move the old key to a temporary file or `GETAFJOB_MASTER_KEY_OLD`, put the new key into `$GETAFJOB_SECRETS_DIR/master_key`.
3. Recreate `serve` and `worker` with `GETAFJOB_MASTER_KEY_OLD` pointing to the previous key while `master_key` holds the new one, then re-wrap all data keys:
   ```bash
   docker compose -f deploy/compose.yaml -f deploy/compose.prod.yaml exec -T \
     -e GETAFJOB_MASTER_KEY_OLD="$(cat /etc/getafjob/secrets/master_key.old)" \
     serve /usr/local/bin/getafjob admin rotate-master-key
   ```
4. Once rotation finishes cleanly, remove `GETAFJOB_MASTER_KEY_OLD` and delete `master_key.old`.

### Maintenance Mode

Blocks non-admin requests (`503 Service Unavailable`) and pauses background queue dispatch:

```bash
docker compose -f deploy/compose.yaml -f deploy/compose.prod.yaml exec -T serve \
  /usr/local/bin/getafjob admin maintenance on -message "Upgrading PostgreSQL, back in 10 minutes."

docker compose -f deploy/compose.yaml -f deploy/compose.prod.yaml exec -T serve \
  /usr/local/bin/getafjob admin maintenance off
```

When `serve` is stopped or restarting, Caddy serves its static 503 maintenance page automatically from `deploy/maintenance/index.html` ([deploy/Caddyfile](deploy/Caddyfile)).

### User & Data Management

```bash
admin sign-out -email user@example.com
admin disable -email user@example.com
admin enable -email user@example.com
admin export-user -email user@example.com -out /tmp/export.zip
admin delete-user -email user@example.com   # crypto-shreds DEK
```

### Several People on One Instance

The server runners send every application from the server's one public address. Greenhouse and Ashby treat
applications of different people from one address as possible fraud, so on an instance with several people the
applications of each can be held back or rejected. getafjob does not hide this with rotating proxies or other
disguise ([ADR 0015](adr/0015-humans-handle-checks-no-disguise.md)); each person applies from their own connection instead:

- Switch on home runners (`GETAFJOB_HOME_RUNNER_ENABLED=true`) and, where wanted, the browser extension
  (`GETAFJOB_EXTENSION_ENABLED=true`).
- Each person connects a home runner under Settings > Integrations and picks it under Settings > Automation.

From two people in 30 days on the server runners, Admin > Runners shows a warning with the count. A single person
on their own instance needs nothing of this.

## 6. Observability (Optional)

Enable the `observability` Compose profile (`otel-collector`, `prometheus`, `tempo`, `loki`, `grafana`) and set `GETAFJOB_OTEL_ENDPOINT=http://otel-collector:4318`:

```bash
GETAFJOB_OTEL_ENDPOINT=http://otel-collector:4318 \
  docker compose -f deploy/compose.yaml -f deploy/compose.prod.yaml --profile observability up -d
```

Grafana (`127.0.0.1:3000`), Prometheus (`127.0.0.1:9090`), Tempo (`127.0.0.1:3200`), and Loki (`127.0.0.1:3100`) bind strictly to localhost so you can tunnel via SSH without exposing telemetry ports publicly.

### Alerts

Prometheus checks `deploy/observability/alerts.yaml`: worker or site down, errors on the pages, a stuck queue, applications
planned but none sent, forms of one job system failing, mails not going out, payments failing or calls of Stripe not worked off,
declarations waiting for you, old backups. Alertmanager (`127.0.0.1:9093`) shows them, and mails them once you gave it an
address:

```bash
cp deploy/observability/alertmanager.yaml /etc/getafjob/alertmanager.yaml   # fill in the server and your address
export GETAFJOB_ALERTMANAGER_CONFIG=/etc/getafjob/alertmanager.yaml
export GETAFJOB_ALERTMANAGER_PASSWORD=/etc/getafjob/alert-mail-password     # the file with the password alone
```

A server that is off cannot say so: let a service elsewhere open `https://<domain>/healthz` every minute.

The page Business in the admin area shows accounts, active agents, applications sent and confirmed, the share that went
out without asking anybody, and the plans.
