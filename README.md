# getafjob

Applies to IT jobs for you. Drop your CV, answer a few questions, start the agent: it finds jobs that fit, writes the
application, fills in the employer's form and sends it. You hear from it when somebody wants to talk to you.

It works without a language model and without any paid service.

[![CI](https://github.com/1xxn/getafjob/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/1xxn/getafjob/actions/workflows/ci.yml)
[![Go version](https://img.shields.io/github/go-mod/go-version/1xxn/getafjob?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/github/license/1xxn/getafjob)](LICENSE)

Run it for yourself, or for others: with invitations, a waitlist or open sign-up. One binary, PostgreSQL, Docker Compose.

![The agent: an invitation to answer, the application being filled in, what comes next and what happened today](docs/images/agent.png)

## How it works

1. **Search.** Career pages and application systems of employers, public job feeds, the German employment agency and the
   public searches of LinkedIn, XING and StepStone, around the clock. New postings show up within minutes.
2. **Rank.** Every job gets a fit with its reasons: titles, places, remote, salary, languages, skills. Rules plus a small
   embedding model that runs in the process, no external service.
3. **Read the form first.** Before it chooses a job, the agent reads the form and applies first where it can answer
   everything alone. A question never holds anything up: an answer unlocks more jobs, and is asked for once.
4. **Apply.** A sandboxed Chromium fills in the form on the employer's site, checks what it filled in and sends it, with
   your CV put in order for the job and a letter made from your own words, if you want that. Your answers, your profile
   and your documents are the only sources. What was sent, and where each value came from, stays with the application.
5. **Follow up.** Every user can have an application address: codes go into the waiting form, confirmations, invitations
   and rejections find their application, and everything is forwarded to the user.

CAPTCHAs are collected and shown one after the other when you are there. Say what should be different in a sentence, "no
consultancies, only remote, at least 80k", and take it back with a tap.

You choose how far it goes: it sends on its own, shows you the first three, or shows you every application, and how many go
out a day. One tap pauses it.

| Every application keeps its mails and its proof | What the agent knows about you |
|---|---|
| ![An invitation with its appointments, the mails and what the company has from you](docs/images/application.png) | ![Statements about the user, each with its value to tap](docs/images/me.png) |

All pictures show invented people, companies and numbers.

| What came of it | Running it for others |
|---|---|
| ![Sent, confirmed, answered, invited, week by week and by kind of job](docs/images/results.png) | ![The console: whether everything runs and what needs the operator](docs/images/console.png) |

Whoever runs it for others gets a console that starts with what needs them: customers, support by ticket and live chat,
sources, money, operation and a log of every action. Plans, codes, refunds and invoices work with Stripe and stay away
without a key.

What to expect, measured on public forms and postings nobody had looked at before (2026-12-25 and 26):

| | |
|---|---|
| Form reached, without pages behind a bot check or an account | 43 of 47 postings (91 %), 15 application systems |
| Forms of fitting jobs in Germany, Austria, Switzerland or remote without an open question | 195 of 312 (63 %); the agent takes those first |
| Forms with something wrong in them | 16 of 351 (5 %) |
| Jobs the agent would pick that fit, for 20 invented people on 2,068 postings | 124 of 145 (86 %), by rules written before and after one round of tuning; 73 of 112 (65 %) without it |
| Dry run on 30 real forms, invented data, nothing sent | 30 opened and filled, 20 complete but for the file left out on purpose |

Because of the 5 %, the first three applications wait for your look unless you choose otherwise. `go test -run TestForms
./internal/app` repeats the measurement on the 550 forms in the repository. Not measured yet: how many employers answer. Postings that only say "Remote" are
settled from their text and the company's other jobs, or left to you.

What it never does: make up a fact about you, apply twice, solve a CAPTCHA, hide that it is a browser, or accept
marketing. Talent pools, recordings and background checks each need a tick of your own. The reasons are in
[ADR 0044](docs/adr/0044-agent-without-a-language-model.md), [ADR 0042](docs/adr/0042-autopilot.md) and [ADR 0015](docs/adr/0015-humans-handle-checks-no-disguise.md).

## Try it

Prerequisites: **Go 1.27+** (see [go.mod](go.mod)) and **Docker** with Compose v2.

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
  /usr/local/bin/getafjob admin invite -email max.mustermann@example.com -role owner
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
| `GETAFJOB_MAIL_DOMAIN` | application addresses for users; needs the `mail` role and DNS records |
| `GETAFJOB_STRIPE_KEY` | paid plans; without it there are no plans, prices or limits |
| `GETAFJOB_APPLICATIONS_PER_MONTH` | how many applications a user may send in 30 days |
| `GETAFJOB_ANTHROPIC_API_KEY` | optional: Claude answers form questions the profile settles but no rule reads, for users who allow it |

## Roles of the binary

`cmd/getafjob` compiles to a single static binary (`CGO_ENABLED=0`) invoked by subcommand:

| Role / Command | Purpose |
|---|---|
| `serve` | Serves the HTMX/templ web UI, JSON API (`v1`), SSE updates, and the Connect RPC runner gateway |
| `worker` | Runs River background queues: board crawls, matching, inbox rules, notifications, cleanup, and planning |
| `runner` | Drives sandboxed headless Chromium via `go-rod`; leases jobs from `serve` over Connect RPC with zero DB access |
| `mail` | Receives the mail to application addresses over SMTP (optional) |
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
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Usual pay (`internal/platform/pay`) comes from the
[Statistisches Bundesamt (Destatis), Genesis-Online](https://genesis.destatis.de/datenbank/online/statistic/62361/table/62361-0034),
2025, own selection, licensed under [dl-de/by-2-0](https://www.govdata.de/dl-de/by-2-0).
