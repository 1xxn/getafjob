# Production Deployment & Operations

Production runs the same container topology as local development (`deploy/compose.yaml`), layered with [deploy/compose.prod.yaml](deploy/compose.prod.yaml) to pull signed GHCR images, enable Let's Encrypt/ZeroSSL ACME via Caddy, and apply memory/PID resource limits.

**The short way:** [deploy/install.sh](../deploy/install.sh) does sections 1 to 3 on a fresh Debian or Ubuntu server, with questions and checks:

```bash
apt-get update && apt-get install -y git
git clone https://github.com/1xxn/getafjob /opt/getafjob && /opt/getafjob/deploy/install.sh
```

Running the service day by day is in the [operator handbook](operations.md), records and texts for data protection in [privacy-records.md](privacy-records.md).

## 1. Prerequisites

- Linux server with Docker Engine and Docker Compose v2.
- Public DNS `A`/`AAAA` records pointing your `GETAFJOB_DOMAIN` to the host, with TCP `80`/`443` and UDP `443` reachable.
- An outbound SMTP server (`GETAFJOB_SMTP_URL`) for invitations, recovery links, and notifications.
- *(Optional for automated CD)* GitHub Actions environment secrets (`DEPLOY_SSH_HOST`, `DEPLOY_SSH_KEY`, `DEPLOY_SSH_USER`, `DEPLOY_SSH_PORT`, `DEPLOY_SSH_KNOWN_HOSTS`) used by [.github/workflows/deploy.yml](.github/workflows/deploy.yml).

### AppArmor on Ubuntu

Chromium's renderer namespace sandbox needs unprivileged user namespaces. Look at [deploy/seccomp/README.md](deploy/seccomp/README.md): on hosts with AppArmor `apparmor_restrict_unprivileged_userns=1`, add an AppArmor policy permitting `userns` for the runner container or configure the host profile accordingly instead of disabling `--no-sandbox`.

## 2. Host Setup & Secrets

Keep production secrets outside the repository directory. The directory belongs to root alone (0700); the files in it are readable (0444), because Compose mounts them with the mode of the host and the services do not run as root:

```bash
sudo install -d -m 0700 -o root -g root /etc/getafjob/secrets /var/lib/getafjob/deploy
```

`deploy/deploy.sh` makes every random secret that is missing, also those a new version adds.

Required secret files in `$GETAFJOB_SECRETS_DIR`:

| File | Generator / Content |
|---|---|
| `db_password` | Random string (`getafjob admin gen-secret`) for Postgres owner role `getafjob` |
| `db_app_password` | Random string (`getafjob admin gen-secret`) for RLS-restricted runtime role `getafjob_app` |
| `master_key` | 32 random base64url bytes (`getafjob admin gen-secret`) wrapping user data keys |
| `runner_secret` | >= 32 character shared secret (`getafjob admin gen-secret`) for runner-to-gateway RPC |
| `reader_secret` | >= 32 character shared secret (`getafjob admin gen-secret`) for worker-to-reader requests (ADR 0041) |
| `smtp_url` | e.g. `smtps://user:pass@smtp.example.com:465` or `smtp://user:pass@smtp.example.com:587` |
| `db_backup_password` | Random string for the role `getafjob_backup`, which reads everything and writes nothing. Only `migrate` and `backup` get it |
| `backup_password` | Random string that encrypts the backups. **Keep a copy of it and of `master_key` in another place** |
| `backup_access_key`, `backup_secret_key` | Key pair for S3, or user and password of a rest server; empty otherwise |
| `backup_ssh_key`, `backup_known_hosts` | Private key and the server's keys for `sftp:`; empty otherwise |

Settings go into `/etc/getafjob/getafjob.env` (staging: `/etc/getafjob/staging/getafjob.env`), one `NAME=value` a line; [configuration.md](configuration.md) has all of them:

```bash
GETAFJOB_DOMAIN=jobs.example.com
GETAFJOB_ACME_EMAIL=ops@example.com
GETAFJOB_BACKUP_REPOSITORY=s3:https://s3.example.com/getafjob-backups
```

## 3. Deploying & Rolling Back

```bash
ln -s /opt/getafjob/deploy/getafjob /usr/local/bin/getafjob
getafjob update v0.1.0     # or without a version: the newest release
getafjob rollback
```

Both run [deploy/deploy.sh](../deploy/deploy.sh); what it does step by step is in the [handbook](operations.md#updates). Production runs signed images only, so `cosign` has to be installed. The workflow [deploy.yml](../.github/workflows/deploy.yml) does the same over SSH.

After initial startup, generate your first admin invitation. The worker adds the built-in employer board catalog
before its first crawl (`getafjob admin boards import` does the same by hand).

```bash
getafjob admin invite -email you@example.com -role owner
```

An `owner` runs the instance, `support` sees customers and applications only. The console opens for nobody without a
passkey: on your first visit you set one up. After that only a sign-in with a passkey adds another, so whoever gets into
your mailbox does not get into the console. Add a second one on another device. If you lose them all,
`admin reset-passkeys -email you@example.com` on the server lets you begin again. What cannot be undone asks for the
passkey once more. Every action in the console and on the command line is in the operator log, which nobody can change
from the application.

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

The plans are rows of the table `plans`: name, applications in 30 days, price and, for a pass, its days. A pass is paid
once and ends by itself. A change is a new version that holds for new orders, running contracts keep theirs. Without a
Stripe key nothing of this exists.

1. In Stripe create a restricted key with write access to Customers, Checkout Sessions, Customer portal, Prices, Products,
   Coupons, Subscriptions, Payment Intents and Refunds, and read access to Invoices and Charges. Put it into `stripe_key`
   next to the other secrets.
2. Add a webhook for `https://<domain>/billing/webhook` with the events `checkout.session.completed`,
   `checkout.session.async_payment_succeeded`, `customer.subscription.updated`, `customer.subscription.deleted`,
   `invoice.paid`, `invoice.payment_failed`, `charge.refunded` and `refund.failed`. Put its signing secret into
   `stripe_webhook_secret`.
3. In the customer portal's settings allow changing the payment method and nothing else: changing, cancelling and
   withdrawing happen in getafjob, because the law asks for its own buttons and confirmations.
4. Under Billing, let Stripe retry failed payments for 14 days or less, and switch off its own mails about them. The plan
   goes on for 14 days with reminders on days 3, 7 and 12, then getafjob ends it.
5. If you charge VAT, create an inclusive tax rate and set `GETAFJOB_STRIPE_TAX_RATE=txr_...`. Fill in your address and tax ID
   for the invoices in Stripe. Above 10,000 EUR a year to consumers in other EU countries their VAT applies: register for
   the One Stop Shop, enter the countries under Stripe Tax and set `GETAFJOB_STRIPE_AUTOMATIC_TAX=true` instead of the rate.
   Every order keeps the country the customer named and the one of the payment as evidence. Ask your tax adviser.
6. Set the operator variables and deploy with the overlay:

```bash
export COMPOSE_FILES="-f deploy/compose.yaml -f deploy/compose.prod.yaml -f deploy/compose.billing.yaml"
```

Use Stripe's test mode first (keys with `sk_test_` or `rk_test_`). Cancellations and withdrawals from people who are not
signed in reach you by mail and on the page Business in the admin area; carry them out there. `admin user-plan` still gives a
user another limit, and no payment changes it.

Refunds made in Stripe's dashboard are taken over and the customer hears of them, too. When an account with a contract is
deleted, a sealed record of its orders, amounts, declarations and accepted terms stays for `GETAFJOB_CONTRACT_YEARS` years
after the end of the year. It can be found by the address of the account only.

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

The service `backup` runs with the others and needs only its place, `GETAFJOB_BACKUP_REPOSITORY`. Kinds, times, restore and what happens afterwards: [handbook](operations.md#backup).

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
getafjob maintenance on -message "Upgrading PostgreSQL, back in 10 minutes."

getafjob maintenance off
```

When `serve` is stopped or restarting, Caddy holds requests for 20 seconds and then serves a page that loads again on its own from `deploy/maintenance/index.html` ([deploy/caddy/Caddyfile](../deploy/caddy/Caddyfile)).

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

- Switch it on with `GETAFJOB_HOME_RUNNER_ENABLED=true` and `GETAFJOB_EXTENSION_ENABLED=true`.
- Each person adds the browser extension under Settings, "Your browser", and connects it with a click
  ([ADR 0045](adr/0045-browser-extension-sends-from-the-users-connection.md)). While that browser was there within the last
  day, applications to Greenhouse and Ashby go out from it and wait for it; without one the server sends them.
- Under "For advanced users" there is a program that does the same without an open browser. It is connected with a code.

Which systems need the own connection is in the console under Settings, "Own connection": from the server, own connection
first, or only the own connection. The last one leaves an application to its user when nothing is connected.

**The extension.** Build it for your address and give the zip to the Chrome Web Store (texts in `extension/store/`):

```sh
go run ./internal/device/extension -site https://jobs.example.org -zip getafjob-extension.zip
```

It can talk to this address, Greenhouse and Ashby, and to nothing else. Set `GETAFJOB_EXTENSION_URL` to its page in the store;
until then the settings explain how to load the folder by hand. Letters and tailored CVs of these applications are printed by a
runner of the server, so at least one has to run. The run itself lives in the `serve` process: with several of them behind one
address, requests of one client have to reach the same one.

Extension and program talk to the public address over HTTPS (`/runner.v1.*`); a proxy in front of it has to pass that path on and must not
cut off requests that take 25 seconds. They reach nothing with the secret of the server's runners, and those reach nothing there.

**What people see when they start the program.** The files are signed for the updates and have checksums and provenance, but they carry
no certificate Windows or Apple knows. So Windows shows "Windows protected your PC" with an unknown publisher (More info, Run
anyway), and a browser may call the download unusual. macOS refuses the first start until it is allowed under System Settings,
Privacy & Security, "Open Anyway", and then opens the program in a Terminal window. On computers of a company the rules there
may forbid it altogether. Only certificates change that: an Authenticode certificate for Windows, whose reputation still has to
grow, and a paid Apple Developer account with notarization.

The switches are in the console under Settings. A single person on their own instance needs nothing of this.

## 6. Observability

Metrics and alerts are on in production and need about 100 MB of memory: [handbook](operations.md#alerts). For dashboards, traces and logs start the profile, too:

```bash
echo GETAFJOB_OTEL_CONFIG=config.yaml >> /etc/getafjob/getafjob.env
getafjob compose --profile observability up -d
```

Grafana (`127.0.0.1:3000`, with the traces of Tempo and the logs of Loki), Prometheus (`127.0.0.1:9090`) and Alertmanager (`127.0.0.1:9093`) listen on localhost only; use an SSH tunnel.

The page Business in the admin area shows accounts, active agents, applications sent and confirmed, the share that went
out without asking anybody, and the plans.
