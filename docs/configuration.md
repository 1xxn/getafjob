# Configuration

Every role reads the same environment variables. Each `GETAFJOB_<NAME>` can be given as `GETAFJOB_<NAME>_FILE`
instead; the value is then read from that file (Docker secrets; one trailing newline is removed). Setting both is
an error. Unknown `GETAFJOB_*` variables are reported as a warning (typos), with their names only.

| Variable | Default | Roles | Meaning |
|---|---|---|---|
| `GETAFJOB_HTTP_ADDR` | `:8080` | serve | address of web UI, API and gateway |
| `GETAFJOB_HEALTH_ADDR` | `:8081` | worker, runner | internal `/healthz` and `/readyz` |
| `GETAFJOB_GATEWAY_ADDR` | `:8090` | serve | runner gateway (Connect RPC), only on the internal gateway network |
| `GETAFJOB_RUNNER_SECRET` | none | serve, runner | shared secret of the server's runners, at least 32 characters (`admin gen-secret`); empty keeps the gateway off |
| `GETAFJOB_RUNNER_KIND` | `server` | runner | `server` for the runners of this instance (they authenticate with `GETAFJOB_RUNNER_SECRET`), `home` for a home runner: `GETAFJOB_RUNNER_SECRET` then holds the user's home runner token (Settings > Integrations) and the runner leases only that user's runs |
| `GETAFJOB_GATEWAY_URL` | none | runner | where the runner reaches the gateway, e.g. `http://serve:8090`; empty: the runner only self-tests |
| `GETAFJOB_DEV_FIXTURE_HOST` | none | serve | development only: `host:port` of the fixture site whose plain http origin may take form values (`deploy/compose.dev.yaml`); ignored unless `GETAFJOB_PUBLIC_URL` is local |
| `GETAFJOB_DEV_STYLEGUIDE` | `false` | serve | development only: serve the design system style guide at `/dev/styleguide` (signed in users) |
| `GETAFJOB_RUNNER_PARALLEL` | `3` | runner | runs one runner works on at the same time (1 to 16); a run waiting for the user frees its slot, open browsers stay below twice this number. Size memory at about 500 MB per browser |
| `GETAFJOB_QUESTION_HOLD` | `2m` | runner | how long a run keeps its browser when it only asks form questions (30s to 15m); then the browser closes, the application waits for the answers and the answer starts a new run. Captchas, codes and sign-ins keep the 15 minute hold |
| `GETAFJOB_PUBLIC_URL` | `https://localhost:8443` | serve, worker | public address behind Caddy (links, cookies, WebAuthn) |
| `GETAFJOB_DATABASE_URL` | none | serve, worker, migrate | `postgres://user@host:5432/db?sslmode=…` |
| `GETAFJOB_DATABASE_PASSWORD` | none | serve, worker, migrate | overrides the password in the URL; use `_FILE` |
| `GETAFJOB_DATABASE_APP_PASSWORD` | none | migrate | password migrate sets on the application role `getafjob_app` (serve and worker log in with it) |
| `GETAFJOB_LOG_LEVEL` | `info` | all | `debug`, `info`, `warn`, `error` |
| `GETAFJOB_LOG_FORMAT` | `json` | all | `json` or `text` |
| `GETAFJOB_BROWSER_BIN` | lookup | runner | Chromium/headless-shell binary |
| `GETAFJOB_EGRESS_PROXY` | none | runner, worker | egress proxy, e.g. `http://egress:4750` |
| `GETAFJOB_OTEL_ENDPOINT` | none | serve, worker | OTLP/HTTP endpoint for traces and metrics, e.g. `http://otel-collector:4318`; empty: telemetry off |
| `GETAFJOB_SHUTDOWN_TIMEOUT` | `20s` | all | graceful shutdown limit (1s to 5m) |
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
| `GETAFJOB_APPLICATIONS_PER_MONTH` | `0` | serve, worker | applications a user may send in 30 days; `0`: no limit. `admin user-plan` gives a user another number, also for a time |
| `GETAFJOB_SIGNUP` | `closed` | serve | who may create an account: `closed` (invitations only), `waitlist` (visitors leave an address, `admin waitlist invite <n>` lets them in) or `open` (visitors get a link by mail). Both show the product page to visitors and need the operator variables and an SMTP server |
| `GETAFJOB_OPERATOR_NAME`, `GETAFJOB_OPERATOR_ADDRESS`, `GETAFJOB_OPERATOR_EMAIL` | none | serve | who runs the instance, for imprint, privacy policy and terms; address lines separated by `;`. The texts are a starting point: have them checked for your case |
| `GETAFJOB_OPERATOR_PHONE`, `GETAFJOB_OPERATOR_DETAILS` | none | serve | more lines of the imprint, such as register and VAT ID; separated by `;` |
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
| `GETAFJOB_EXTENSION_ENABLED` | `false` | serve | the browser extension: pairing under Settings > Integrations and the API under `/api/v1/assist` (otherwise 404; tokens of an earlier pairing stop working). The dev stack and staging turn it on |
| `GETAFJOB_HOME_RUNNER_ENABLED` | `false` | serve | the home runner: users may send from their own computer (connection key under Settings > Integrations, choice under Automation); otherwise the gateway refuses home runner keys and applications of users who chose it wait until they pick the server. The dev stack and staging turn it on |
| `GETAFJOB_NTFY_ENABLED` | `false` | serve, worker | ntfy push messages: the ntfy fields under Settings > Notifications and their delivery; stored ntfy settings stay. The dev stack and staging turn it on |
| `GETAFJOB_MAILBOX_ENABLED` | `false` | serve, worker | mailbox tracking: the IMAP settings under Settings > Integrations, the inbox check every 15 minutes and its status suggestions; stored mailboxes stay. The dev stack and staging turn it on |
| `GETAFJOB_EASY_APPLY_ENABLED` | `false` | serve | allows LinkedIn/Indeed Easy Apply with the user's own session cookies (each user still opts in); portal runs go one at a time per user and portal ([architecture.md](architecture.md#security-model)) |

`getafjob admin env` lists all variables; `getafjob admin check-config` validates the current environment without
printing values. Secret values never appear in logs or error messages.
