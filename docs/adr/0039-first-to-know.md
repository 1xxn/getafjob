# 0039. First to know: new postings within minutes

- Status: accepted
- Date: 2026-12-04
- Deciders: maintainer

## Context and problem statement

The user uploads a CV and wants every fitting job, the newest on top, so they can apply among the first. A posting
counts when getafjob knows it soon after the company publishes it, on its own careers page or anywhere else
([0038](0038-find-every-it-job-by-channel.md) covers where). Today a crawl runs every 6 hours (at least every 30
minutes), reads every source to the end, writes nothing until the slowest source is done (portals have 45 minutes
each), then loads details and rescores every open job for every user. Saved searches alert once an hour. A posting
can wait seven hours before the user sees it, and the job list sorts by fit. How does a new posting reach the user
within minutes?

## Decision drivers

- Time to detect counts as much as coverage: the first applicants get read.
- [0015](0015-humans-handle-checks-no-disguise.md) stays; sites are read politely: per-site pacing, conditional
  requests, a time budget per pass, one IP.
- Few users; the cost is requests to the sites, not CPU.

## Considered options

1. Crawl everything more often (interval 30 minutes).
2. A frequent watch pass that only looks for new postings, beside the full crawl.
3. Push from the sources (webhooks, feeds).

## Decision outcome

Chosen option: 2. Option 1 multiplies requests for lists that rarely change and still waits for the slowest
source; option 3 exists only for a few systems and needs the employer's consent.

- **Watch pass** every 10 minutes (`GETAFJOB_WATCH_INTERVAL`, 5 minutes at least), on its own queue beside the full
  crawl, sharing its per-site pacing. It reads where new postings show up first, within a budget (5 minutes to
  read, 3 to load details): the Bundesagentur's IT jobs of the last day; LinkedIn's newest jobs of the last day for
  a few of the users' searches per pass, in turns; and the boards with IT jobs, with conditional requests, at most
  300 per pass: the busy ones (a new job within 14 days) first in every pass, up to two thirds of it, the others
  with the rest, each at least every hour as far as that reaches (600 an hour). Portals
  without a verified sort by date follow once they have one. A board read in full closes its gone jobs as in the
  crawl; searches capped to the last day close nothing, and jobs added by URL stay with the crawl. A crawl never
  closes a job that a pass listed after the crawl began.
- **Right away:** a new job gets its details, is matched for every user (only the new jobs, not the whole index),
  and the job list and the bell hear of it through the live events.
- **Newest first:** the job list shows fitting jobs newest first, with the time since getafjob found them; "best
  fit" stays a sort option.
- **Alert at once:** new jobs at or above the user's minimum fit are announced right after they are matched, one
  alert per pass naming the best one (Web Push and ntfy unless turned off, the mail bundle when chosen), quiet
  hours respected. A crawl and a pass never announce the same job twice.
- **Measured:** a job keeps the time its source says it went online (where the source gives a time, not only a
  day; exactly midnight counts as a day) and the source that found it. Admin > Sources shows the median lag and the
  lag 9 in 10 jobs stay within per job system over 7 days, and the slowest boards. Jobs published before the window
  stay out, so a board read for the first time does not count its old jobs. LinkedIn and the Bundesagentur give
  only a day and are not measured.

### Consequences

- Good, because a new posting on a busy board, at the Bundesagentur or on LinkedIn reaches the index within about
  10 to 20 minutes.
- Good, because the full crawl keeps its job (completeness, closing, the registry) and its budgets.
- Bad, because the pass adds requests: one conditional request per busy board per pass, one per other board with
  IT jobs per hour, a few Bundesagentur pages and about 25 LinkedIn pages per pass.
- Bad, because boards without new jobs for a while are read hourly, not every pass (with more than about 600 of
  them, less often; the full crawl still reads every one), and portals without a sort by date wait for the full
  crawl.

## More information

Goal stated by the maintainer on 2026-12-04. Epic and issues: milestone "Phase 12: Freshness".
