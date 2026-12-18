# 0041. A reader for Workday boards behind bot checks

- Status: accepted
- Date: 2026-12-18
- Deciders: maintainer

## Context and problem statement

Workday's data center wd1 answers most requests of the crawler's HTTP client with a bot check, whatever the pace
(ADR 0040): in three hours 3 of its 62 boards with IT jobs were read. A second channel (LinkedIn by employer) would
find only part of their jobs (#806). The boards must be read from Workday, completely.

## Decision drivers

- Complete: every job of the board, from Workday itself.
- No disguise (ADR 0015): no faked fingerprint or user agent, no proxies, no solved challenges.
- The normal crawler stays the first way: it is fast and light where it works.
- Applications stay apart: the runner of the applications reaches only what it must.

## Considered options

1. LinkedIn guest search by employer for unreachable boards.
2. A reader: a Chromium of its own that opens the board's public career page and asks the job API from it, as the
   page itself does, only after the crawler met a bot check.

## Decision outcome

Chosen option 2. Measured on 18 December 2026 with the runner image's headless Chromium (sandbox on, egress proxy,
same address as the crawler): the career pages of all 62 wd1 boards opened without a bot check and 246 of 246
requests to their job API answered, 60 of them in a row three seconds apart. The crawler met bot checks at the same
time.

- Role `reader` in the runner image, service `reader`: no gateway, no database, no queue, nothing of the
  applications. It reaches the web through the egress proxy, the worker on the internal network `readers`, with the
  secret `reader_secret`. It takes only GET and POST to `/wday/cxs/` of Workday's own hosts.
- The worker's client sends a Workday request through the reader only when it met a bot check, and the next requests
  to that data center while it rests (2 to 10 minutes, ADR 0040). Afterwards the crawler asks again first.
- The reader keeps up to four career pages open, closes them after three minutes unused and its browser when none is
  left. Its requests keep the 3 second gap per data center.
- A challenge on the career page is reported as a bot check; the board is then deferred like before.

### Consequences

- Good, because the boards behind bot checks are read completely from Workday.
- Good, because nothing changes where the crawler gets through.
- Bad, because a browser costs memory (one container, up to 1 GB) and a board read through it takes seconds longer.
- Bad, because Cloudflare may start to check the browser too; the reader then reports bot checks and the live panel
  shows them.
