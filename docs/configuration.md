# Configuration

Every role reads the same environment variables. Each `GETAFJOB_<NAME>` can be given as `GETAFJOB_<NAME>_FILE`
instead; the value is then read from that file (Docker secrets; one trailing newline is removed). Setting both is
an error. Unknown `GETAFJOB_*` variables are reported as a warning (typos), with their names only.

Some of these are only the default: sign-up, the free allowance, the optional features, the job portals and the name of
the operator can be changed in the console while the service runs. What is changed there wins over the variable until it
is reset, and takes effect everywhere within 30 seconds.

| Variable | Default | Roles | Meaning |
|---|---|---|---|
| `GETAFJOB_HTTP_ADDR` | `:8080` | serve | address of web UI, API and gateway |
| `GETAFJOB_HEALTH_ADDR` | `:8081` | worker, runner | internal `/healthz` and `/readyz` |
| `GETAFJOB_GATEWAY_ADDR` | `:8090` | serve | runner gateway (Connect RPC), only on the internal gateway network |
| `GETAFJOB_RUNNER_SECRET` | none | serve, runner | shared secret of the server's runners, at least 32 characters (`admin gen-secret`); empty keeps the gateway off |
| `GETAFJOB_RUNNER_KIND` | `server` | runner | `server` for the runners of this instance (they authenticate with `GETAFJOB_RUNNER_SECRET`), `home` for a home runner: `GETAFJOB_RUNNER_SECRET` then holds the user's home runner token (made under Settings) and the runner leases only that user's runs |
| `GETAFJOB_GATEWAY_URL` | none | runner | where the runner reaches the gateway, e.g. `http://serve:8090`; empty: the runner only self-tests |
| `GETAFJOB_DEV_FIXTURE_HOST` | none | serve | development only: `host:port` of the fixture site whose plain http origin may take form values (`deploy/compose.dev.yaml`); ignored unless `GETAFJOB_PUBLIC_URL` is local |
| `GETAFJOB_RUNNER_PARALLEL` | `3` | runner | runs one runner works on at the same time (1 to 16); a run waiting for the user frees its slot, open browsers stay below twice this number. Size memory at about 500 MB per browser |
| `GETAFJOB_QUESTION_HOLD` | `2m` | runner | how long a run keeps its browser when it only asks form questions (30s to 15m); then the browser closes, the application waits for the answers and the answer starts a new run. Captchas, codes and sign-ins keep the 15 minute hold |
| `GETAFJOB_PUBLIC_URL` | `https://localhost:8443` | serve, worker | public address behind Caddy (links, cookies, WebAuthn) |
| `GETAFJOB_DATABASE_URL` | none | serve, worker, migrate | `postgres://user@host:5432/db?sslmode=…` |
| `GETAFJOB_DATABASE_PASSWORD` | none | serve, worker, migrate | overrides the password in the URL; use `_FILE` |
| `GETAFJOB_DATABASE_APP_PASSWORD` | none | migrate | password migrate sets on the application role `getafjob_app` (serve and worker log in with it) |
| `GETAFJOB_DATABASE_BACKUP_PASSWORD` | none | migrate | password migrate sets on the role `getafjob_backup`, which reads everything and changes nothing |
| `GETAFJOB_BACKUP_REPOSITORY` | none | backup | where the backups go: `s3:https://host/bucket`, `sftp://user@host/path`, `rest:https://host/path` or a directory (development, or with `GETAFJOB_BACKUP_LOCAL`) |
| `GETAFJOB_BACKUP_PASSWORD` | none | backup | encrypts the backups; use `_FILE`. Keep a copy elsewhere: without it no backup can be read |
| `GETAFJOB_BACKUP_ACCESS_KEY`, `GETAFJOB_BACKUP_SECRET_KEY` | none | backup | key pair for S3, or user and password of a rest server; use `_FILE` |
| `GETAFJOB_BACKUP_SSH_KEY`, `GETAFJOB_BACKUP_KNOWN_HOSTS` | none | backup | private key for `sftp:` and the server's keys as in `known_hosts` (`ssh-keyscan`); use `_FILE` |
| `GETAFJOB_BACKUP_LOCAL` | `false` | backup | allows a directory on the server itself, for those who copy it away on their own |
| `GETAFJOB_BACKUP_INTERVAL` | `5m` | backup | time between two copies of the database's log of changes (10s to 24h): what the loss of the server costs at most |
| `GETAFJOB_ALERTMANAGER_URL` | none | serve | where the open alerts are read, e.g. `http://alertmanager:9093`; empty: none are shown |
| `GETAFJOB_LOG_LEVEL` | `info` | all | `debug`, `info`, `warn`, `error` |
| `GETAFJOB_LOG_FORMAT` | `json` | all | `json` or `text` |
| `GETAFJOB_BROWSER_BIN` | lookup | runner | Chromium/headless-shell binary |
| `GETAFJOB_EGRESS_PROXY` | none | runner, worker | egress proxy, e.g. `http://egress:4750` |
| `GETAFJOB_OTEL_ENDPOINT` | none (production: the collector of the stack) | serve, worker | OTLP/HTTP endpoint for traces and metrics, e.g. `http://otel-collector:4318`; empty: telemetry off |
| `GETAFJOB_SHUTDOWN_TIMEOUT` | `20s` | all | graceful shutdown limit (1s to 5m) |
| `GETAFJOB_DRAIN_TIMEOUT` | `90s` | serve, runner | how long applications that are being sent may take to finish when the process is told to stop, before the shutdown (1s to 5m); the container's `stop_grace_period` has to be longer than both together |
| `GETAFJOB_MASTER_KEY` | none | serve, worker, admin | master key for envelope encryption, 32 bytes base64url (`admin gen-secret`); use `_FILE` |
| `GETAFJOB_MASTER_KEY_OLD` | none | serve, worker, admin | previous master key, only during a rotation ([deployment.md](deployment.md#master-key-rotation)); use `_FILE` |
| `GETAFJOB_BLOB_URL` | none | serve, worker | file store: `file:///var/lib/getafjob/blobs` (volume) or `s3://bucket/prefix?endpoint=https://host&region=…`; plain `http` only for a service name in the Compose network; the endpoint must be reachable from the internal networks |
| `GETAFJOB_BLOB_ACCESS_KEY` | none | serve, worker | S3 access key; use `_FILE` |
| `GETAFJOB_BLOB_SECRET_KEY` | none | serve, worker | S3 secret key; use `_FILE` |
| `GETAFJOB_SMTP_URL` | none | serve, worker, admin | mail server: `smtps://user:pass@host:465` or `smtp://user:pass@host:587` (STARTTLS); `smtp+insecure://host:1025` for local development only; use `_FILE` |
| `GETAFJOB_MAIL_FROM` | `getafjob@localhost` | serve, worker, admin | sender address of all mail |
| `GETAFJOB_VAPID_KEY` | made on first start | serve, worker | P-256 private key for Web Push notifications, 32 bytes base64url (`admin gen-vapid-key`); without one the instance makes its own on the first start and keeps it in the database, wrapped with the master key; use `_FILE` |
| `GETAFJOB_VAPID_SUBJECT` | `mailto:<MAIL_FROM>` | worker | contact URI (`mailto:` or `https://`) in VAPID tokens |
| `GETAFJOB_TIMEZONE` | `Europe/Berlin` | serve, worker | IANA time zone of daily summaries and quiet hours; the notification settings name it |
| `GETAFJOB_PACE` | `true` | worker | automatic applications are planned over the day (8 to 21 o'clock in the instance's time zone), a user's first three with an hour of notice; `false`: they start at once, for tests and demos |
| `GETAFJOB_APPLICATIONS_PER_MONTH` | `0` | serve, worker | applications a user may send in 30 days; `0`: no limit. `admin user-plan` gives a user another number, also for a time |
| `GETAFJOB_APPLICATIONS_FIRST_MONTH` | `0` | serve, worker | the same for the first 30 days of an account; `0`: no other number. Afterwards the count starts anew |
| `GETAFJOB_CONTRACT_YEARS` | `8` | serve, worker, admin | how many years after the end of the year the sealed record of the contracts of a deleted account stays (3 to 10); ask your tax adviser. The console can change it |
| `GETAFJOB_SIGNUP` | `closed` | serve | who may create an account: `closed` (invitations only), `waitlist` (visitors leave an address, `admin waitlist invite <n>` lets them in) or `open` (visitors get a link by mail). Both show the product page to visitors and need the operator variables and an SMTP server |
| `GETAFJOB_OPERATOR_NAME`, `GETAFJOB_OPERATOR_ADDRESS`, `GETAFJOB_OPERATOR_EMAIL` | none | serve, worker, mail | who runs the instance, for imprint, privacy policy and terms; with the e-mail address people can write to support in the app; address lines separated by `;`. The texts are a starting point: have them checked for your case |
| `GETAFJOB_OPERATOR_PHONE`, `GETAFJOB_OPERATOR_DETAILS` | none | serve | more lines of the imprint, such as register and VAT ID; separated by `;` |
| `GETAFJOB_OPERATOR_PROCESSORS` | none | serve | the companies that process data for you, such as hosting, mail and backup, for the privacy policy; separated by `;`, one line each, e.g. `Muster Hosting GmbH, Berlin (server)` |
| `GETAFJOB_STRIPE_KEY` | none | serve, worker | secret key of the Stripe account; use `_FILE`. With it the plans of the table `plans` are sold, and users without one have the free plan's limit; without it there are no plans, prices or limits. Needs the webhook secret, an SMTP server and the operator variables ([deployment.md](deployment.md#sell-plans)) |
| `GETAFJOB_STRIPE_WEBHOOK_SECRET` | none | serve, worker | signing secret of the webhook at `/billing/webhook`; use `_FILE` |
| `GETAFJOB_STRIPE_TAX_RATE` | none | serve, worker | ID of an inclusive tax rate in Stripe (`txr_...`) that the invoices show; empty: the pages do not say that the prices include VAT |
| `GETAFJOB_STRIPE_AUTOMATIC_TAX` | `false` | serve, worker | `true`: Stripe Tax works out the VAT from the customer's country, instead of one rate for all; register the countries in Stripe first and ask your tax adviser. Excludes `GETAFJOB_STRIPE_TAX_RATE` |
| `GETAFJOB_STRIPE_URL` | `https://api.stripe.com` | serve, worker | development only: another address is a stand-in; plain `http` only while `GETAFJOB_PUBLIC_URL` is local |
| `GETAFJOB_GOOGLE_CLIENT_ID`, `GETAFJOB_GOOGLE_CLIENT_SECRET` | none | serve | switch on the sign-in with Google ([deployment.md](deployment.md#sign-in-with-google)); the secret by `_FILE` |
| `GETAFJOB_GOOGLE_ISSUER` | `https://accounts.google.com` | serve | development only: a stand-in for Google |
| `GETAFJOB_CRAWL_INTERVAL` | `6h` | worker | time between two scheduled crawls (30m to 168h); the first one starts as soon as a user has a job title to look for; `0` schedules none (the development stack's default, `GETAFJOB_DEV_CRAWL_INTERVAL` overrides it) |
| `GETAFJOB_EMBED_MODEL` | `/usr/share/getafjob/embed` | serve, worker, admin | directory of the static embedding model for matching and for finding a saved answer to a similar question (shipped in the app image, about 55 MB in memory); empty or missing: matching uses rules alone, and a saved answer is reused only for nearly the same words |
| `GETAFJOB_ANTHROPIC_API_KEY` | none | serve | API key of the Claude API; use `_FILE`. With it, Claude gets the form questions nothing else answers, for users who allow it in their settings: one call per page through the egress proxy (`api.anthropic.com`), with the questions, the posting and the skills, positions, degrees, languages and work preferences of the profile, never with name, contact data, birth date or links. Questions about salary, work permits, health, legal statements, consents and personal data are not sent, and an answer counts only when its quotes are in the profile. Empty: off, nothing is sent. The key's organization pays for the calls |
| `GETAFJOB_ANSWER_MODEL` | `claude-opus-5-6` | serve | the Claude model for `GETAFJOB_ANTHROPIC_API_KEY`. Anthropic keeps requests to the default model for 30 days; an organization with zero data retention needs `claude-opus-5-5` |
| `GETAFJOB_ANSWER_EFFORT` | `medium` | serve | how much the model thinks: `low`, `medium`, `high`, `xhigh` or `max`. A page has to be answered within 50 seconds, so more than `high` rarely fits |
| `GETAFJOB_ANSWER_FALLBACKS` | `true` | serve | let the API answer with another Claude model when the safety check of the chosen one declines a page; turn it off for a model that has no fallback |
| `GETAFJOB_WATCH_INTERVAL` | `10m` | worker | time between two watch passes (5m to 6h, ADR 0039): between full crawls a pass reads the Bundesagentur's and LinkedIn's postings of the last day and the boards with IT jobs (busy ones first in every pass, the others hourly as far as the pass reaches), so a new posting is found within minutes; passes start after the first crawl; `0` schedules none (the development stack's default, `GETAFJOB_DEV_WATCH_INTERVAL` overrides it) |
| `GETAFJOB_SOURCE_COOKIES` | `false` | worker | keep the cookies Workday's sites set and send them back, as any HTTP client may (no other site's); a switch for a measured trial whether that changes their bot checks (#802) |
| `GETAFJOB_READER_URL` | (empty) | worker | where the worker reaches the reader (`http://reader:8095`); empty: no reader. Only a Workday request that met a bot check, and those to its data center while it rests, go through it (ADR 0041) |
| `GETAFJOB_READER_ADDR` | `:8095` | reader | where the reader listens |
| `GETAFJOB_READER_SECRET` | (empty) | worker, reader | shared secret of worker and reader, at least 32 characters; the reader answers nothing without it |
| `GETAFJOB_PORTAL_SEARCHES` | `linkedin,xing,stepstone` | worker | job portals whose public search the crawl reads to the last result page (Germany, Austria, Switzerland, and remote on LinkedIn), comma separated: `linkedin`, `xing`, `stepstone`, `indeed`, `glassdoor`, or `none`. Indeed and Glassdoor refuse every request that is not a disguised browser (HTTP 403), so they are off unless they answer from your server |
| `GETAFJOB_EXTENSION_ENABLED` | `false` | serve | the browser extension: pairing under Settings and the API under `/api/v1/assist` (otherwise 404; tokens of an earlier pairing stop working). The dev stack and staging turn it on |
| `GETAFJOB_HOME_RUNNER_ENABLED` | `false` | serve | the home runner: users may send from their own computer (connection key and choice under Settings); otherwise the gateway refuses home runner keys and applications of users who chose it wait until they pick the server. The dev stack and staging turn it on |
| `GETAFJOB_NTFY_ENABLED` | `false` | serve, worker | ntfy push messages: the ntfy fields among the notices under Settings and their delivery; stored ntfy settings stay. The dev stack and staging turn it on |
| `GETAFJOB_MAILBOX_ENABLED` | `false` | serve, worker | the users' own mailboxes: the IMAP settings under Settings; new mails are read every 15 minutes, every 30 seconds while a form waits for a code. Only mails about an application are kept; stored mailboxes stay when it is off. The dev stack and staging turn it on |
| `GETAFJOB_EASY_APPLY_ENABLED` | `false` | serve | allows LinkedIn/Indeed Easy Apply with the user's own session cookies (each user still opts in); portal runs go one at a time per user and portal ([architecture.md](architecture.md#security-model)) |
| `GETAFJOB_MAIL_DOMAIN` | (empty) | serve, worker, mail | domain of the application addresses, e.g. `jobs.example.org`: every user gets an address of their own that forms are filled in with, and every mail to it goes on to the user. `support@` of this domain takes mails to support. Needs the `mail` role and `GETAFJOB_SMTP_URL`; empty: no such addresses. See [Application mailbox](#application-mailbox) |
| `GETAFJOB_MAIL_HOST` | the domain | mail | name of the receiving server, as in the MX record |
| `GETAFJOB_MAIL_ADDR` | `:2525` | mail | where the SMTP receiver listens; the container maps port 25 to it |
| `GETAFJOB_MAIL_TLS_CERT`, `GETAFJOB_MAIL_TLS_KEY` | (empty) | mail | paths of the PEM files for STARTTLS, read again when they change; without them mails come in unencrypted |

## Application mailbox

`docker compose --profile mail up -d` starts the receiver on port 25. DNS records for the domain `jobs.example.org`, received by the server `mx.example.org`:

| Record | Name | Value |
|---|---|---|
| A, AAAA | `mx.example.org` | address of the server (set `GETAFJOB_MAIL_HOST=mx.example.org`) |
| MX | `jobs.example.org` | `10 mx.example.org.` |
| TXT (SPF) | `jobs.example.org` | `v=spf1 include:<your mail provider> -all`: the servers behind `GETAFJOB_SMTP_URL` |
| TXT or CNAME (DKIM) | `<selector>._domainkey.jobs.example.org` | as the mail provider says; it has to sign mails from this domain |
| TXT (DMARC) | `_dmarc.jobs.example.org` | `v=DMARC1; p=quarantine; rua=mailto:postmaster@example.org` |

The mail provider must allow any sender address of the domain, also in the envelope. The receiver takes mails for known addresses only, passes nothing on to other servers and refuses more than 25 MB. It checks SPF, DKIM and DMARC: mails that fail badly stay in the spam folder, mails that prove nothing change no application without the user. SPF needs the address of the sending server, so the port must not be behind a proxy that hides it. Originals are kept sealed for 30 days, then only the text.

`getafjob admin env` lists all variables; `getafjob admin check-config` validates the current environment without
printing values. Secret values never appear in logs or error messages.
