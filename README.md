# getafjob

Applies to IT jobs for you. Upload a CV, check the key facts, start the autopilot: it finds jobs that fit, fills in the
employer's form and sends it. It calls you only when a site wants to see a human.

[![CI](https://github.com/1xxn/getafjob/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/1xxn/getafjob/actions/workflows/ci.yml)
[![Go version](https://img.shields.io/github/go-mod/go-version/1xxn/getafjob?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/github/license/1xxn/getafjob)](LICENSE)

Run it for yourself, or for others: with invitations, a waitlist or open sign-up. One binary, PostgreSQL, Docker Compose.

![Today: the autopilot is on, one form asks a question nobody else can answer](docs/images/today.png)

## How it works

1. **Search.** Career pages and application systems of employers, public job feeds, the German employment agency and the
   public searches of LinkedIn, XING and StepStone, around the clock. New postings show up within minutes.
2. **Rank.** Every job gets a fit with its reasons: titles, places, remote, salary, languages, skills. Rules plus a small
   embedding model that runs in the process, no external service.
3. **Apply.** A sandboxed Chromium fills in the form on the employer's site, checks what it filled in and sends it. Your
   answers, your profile and your documents are the only sources. What was sent, and where each value came from, stays
   with the application.
4. **Call you.** A CAPTCHA, a code, a sign-in, or a question nobody else can answer. You get a message, open the live
   browser on your phone and finish that one step. An answer is asked for once.

You choose how far it goes: off, "I check each one", or "Send on its own", and how many applications go out a day.

| Every application keeps its proof | You say how far it goes |
|---|---|
| ![An application with what was sent, where each value came from, and the company's confirmation](docs/images/application.png) | ![The autopilot page: mode, limit a day, wishes](docs/images/autopilot.png) |

What to expect, measured with a complete profile and without the language model: about half of the forms go through without
a question. On 147 public forms nobody had read before, mostly jobs in Germany, Austria and Switzerland or remote, it was
53 %. 6 of 1,717 answers there were wrong, in 5 forms; those rules are fixed since. On 112 forms mostly from other
countries it was 33 % before their languages and wordings were added. The other forms ask for one or two things, often
experience no profile holds. `go test -run TestForms ./internal/app` repeats the measurement on 550 of them.

What it never does: make up a fact about you, apply twice, solve a CAPTCHA, hide that it is a browser, or accept
marketing. Talent pools, recordings and background checks each need a tick of your own. The reasons are in
[ADR 0042](docs/adr/0042-autopilot.md) and [ADR 0015](docs/adr/0015-humans-handle-checks-no-disguise.md).

## Try it

Prerequisites: **Go 1.27+** (`1.27.4` in [go.mod](go.mod)) and **Docker** with Compose v2.

```bash
git clone https://github.com/1xxn/getafjob.git
cd getafjob

# Generate local secrets, build images, start all services, and wait until healthy
go tool task dev:up
```

The development stack only reaches invented application forms, so nothing can go to a real employer. Load demo data, or
create an account:

```bash
# Invented users with profiles and 2,000 postings
docker compose -f deploy/compose.yaml -f deploy/compose.dev.yaml exec -T serve \
  /usr/local/bin/getafjob admin demo -fixtures http://fixtures:8080

# Or an invitation link for a new admin account
docker compose -f deploy/compose.yaml -f deploy/compose.dev.yaml exec -T serve \
  /usr/local/bin/getafjob admin invite -email max.mustermann@example.com -role admin
```

Local endpoints:

| Service | URL | Notes |
|---|---|---|
| Web UI & API | `https://localhost:8443` | Reverse-proxied via Caddy (local internal TLS CA) |
| Mailpit UI | `http://127.0.0.1:8025` | Captures outgoing invitations, magic links, and alerts |

To stop the stack:

```bash
go tool task dev:down
```

## Run it for real

[docs/deployment.md](docs/deployment.md) takes a fresh server to a running instance with TLS, backups and signed images. An
SMTP server is needed for sign-in links and messages. Then decide in [docs/configuration.md](docs/configuration.md):

| Setting | What it does |
|---|---|
| `GETAFJOB_SIGNUP` | who gets an account: `closed`, `waitlist` or `open`, with product page, imprint, privacy policy and terms |
| `GETAFJOB_APPLICATIONS_PER_MONTH` | how many applications a user may send in 30 days |
| `GETAFJOB_ANTHROPIC_API_KEY` | optional: Claude answers form questions the profile settles but no rule reads, for users who allow it |

## Roles of the binary

`cmd/getafjob` compiles to a single static binary (`CGO_ENABLED=0`) invoked by subcommand:

| Role / Command | Purpose |
|---|---|
| `serve` | Serves the HTMX/templ web UI, JSON API (`v1`), SSE updates, and the Connect RPC runner gateway |
| `worker` | Runs River background queues: board crawls, matching, inbox rules, notifications, cleanup, and planning |
| `runner` | Drives sandboxed headless Chromium via `go-rod`; leases jobs from `serve` over Connect RPC with zero DB access |
| `migrate` | Applies PostgreSQL (`goose`) and River schema migrations and exits |
| `admin` | Operator CLI (`getafjob admin help`) |
| `healthcheck` | Minimal HTTP/TCP probe (`http://...` or `tcp://...`) for distroless container health checks |
| `version` | Prints build version, commit, and timestamp |

For container networking, package boundaries, and the security model, see [docs/architecture.md](docs/architecture.md).

## Admin CLI

Run commands inside the `serve` (or `migrate` when owner DB privileges are needed) container, or locally with `GETAFJOB_*` configured:

```text
getafjob admin <command>

  boards <import|list>      Import built-in company board catalog or list enabled boards
  crawl                     Enqueue a crawl job immediately
  plan                      Enqueue application planning immediately
  inbox                     Enqueue an IMAP inbox check immediately
  notify summary            Enqueue daily summary notifications
  cleanup                   Run expired token and artifact retention cleanup
  waitlist                  List the waitlist or invite the oldest (invite <count>)
  user-plan                 Applications a user may send in 30 days (-email, [-per-month 100 [-until 2027-01-31]])
  invite                    Create a one-time invitation link (-email, [-role user|admin], [-send], [-locale en|de])
  disable / enable          Disable or re-enable an account (-email)
  sign-out                  Revoke all active sessions for a user (-email)
  export-user               Export a user's personal data to a ZIP file (-email, -out)
  delete-user               Delete a user account and crypto-shred its data key (-email)
  rotate-master-key         Re-wrap all user data keys with GETAFJOB_MASTER_KEY (reads GETAFJOB_MASTER_KEY_OLD)
  maintenance               Manage maintenance mode (on [-message ...] | off | status)
  backup-done               Record a completed backup size (-bytes N)
  env / check-config        List known GETAFJOB_* variables or validate the current environment
  gen-secret                Generate 32 base64url-encoded random bytes
  gen-vapid-key             Generate a Web Push P-256 VAPID key pair
  demo                      Seed local development fixture data
  load-test                 Run concurrent HTTP load tests against a target URL
```

## Development

All tasks are defined in [Taskfile.yml](Taskfile.yml):

```bash
go tool task check          # fmt check, mod tidy diff, go vet, golangci-lint, go test -race, govulncheck, generate check
go tool task test:short     # unit tests only (no Docker required)
go tool task test           # unit + PostgreSQL integration tests (requires Docker)
go tool task test:browser   # Chromium fixture suite inside the runner image
go tool task test:e2e       # full end-to-end suite against the running dev stack
go tool task generate       # regenerate buf protobufs, oapi-codegen, templ views, and sqlc queries
go tool task lint           # run pinned golangci-lint in Docker (--build-tags browser,e2e)
```

## Documentation

- [Configuration Reference](docs/configuration.md): all `GETAFJOB_*` environment variables and `_FILE` secret handling
- [Architecture & Security Model](docs/architecture.md): service topology, module boundaries, runtime flows, and threat controls
- [Production Deployment & Operations](docs/deployment.md): production Compose overlay, signed image deploys/rollbacks, restic backups, key rotation, and observability
- [Architecture Decisions](docs/adr/README.md): why things are built the way they are
- [Security Policy](SECURITY.md): vulnerability disclosure guidelines
- [Contributing](CONTRIBUTING.md): development rules, testing suites, and PR expectations

## License

[MIT](LICENSE)

The place index (`internal/platform/places`) holds data from [GeoNames](https://www.geonames.org), licensed under
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
