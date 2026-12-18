# 0040. Request lanes per Workday data center

- Status: accepted
- Date: 2026-12-18
- Deciders: maintainer

## Context and problem statement

All Workday boards shared one request lane (one request every 3 seconds to myworkdayjobs.com). A watch pass read
7 to 12 of its 75 Workday boards, because the backlog queued its requests in the same lane; boards on wd1 and wd5 went
five hours without a read. Bot checks came in waves, and a bot check rested only its tenant for an hour while the
next tenants were asked at once (#802).

## Decision drivers

- New jobs at known IT boards first (ADR 0039).
- No disguise: no proxies, no faked browser, no solved challenges (ADR 0015). Fewer bot checks may only come from
  asking less, or at better times.
- No board lost: a board not read for want of a turn is no failure.

## Considered options

1. One lane, slower.
2. One lane per Workday data center, a rest after a bot check, the watch before the backlog.

## Decision outcome

Chosen option 2. The egress log of 18 December 2026 (2,399 Workday connections, a bot check is a 36 KB answer) shows:

| data center | connections checked |
|---|---|
| wd5 | 43 % |
| wd1 | 29 % |
| wd103 | 17 % |
| wd3 | 7 % |
| wd12, wd108 and the smaller ones | none of about 480 |

On wd1 the second request after eleven quiet hours was checked: going slower does not prevent the checks there.
Within 30 seconds of a check every second request of the lane was checked; after a minute none on wd3, after two
minutes 11 % and after five 4 % on wd1.

- Each data center is a lane with the 3 second gap (`sources.WorkdayGap`); a watch pass and the backlog read the data
  centers side by side.
- A bot check rests the lane 2 minutes, twice as long when it checks again within 10 minutes of a rest, at most
  10: one probe request per rest (wd1 checked three probes in a row and then answered eight requests in a row).
  Requests wait out a rest of up to 4 minutes. The host rests 30 minutes, twice as long after each further check up
  to 6 hours; an answer ends that.
- A request not sent (`site_busy`, `site_paused`) is no failure: a watch board comes first in the next pass, another
  board is due again after 20 minutes. A bot check is tried three times, 20 minutes apart, before a board waits a day.
- Backlog requests are background requests: they take only slots nobody holds.
- The watch reads the longest unread boards first, busy ones (a new job within a day) 30 minutes ahead of their turn,
  at most 75 per lane and 1,200 per pass (was 300: with lanes side by side a round of the 3,000 boards with IT jobs
  took three hours, and most lanes idled).
- A Workday board keeps the searches its facets gave for 6 hours and skips the unfiltered first page meanwhile.
- A search that listed more than a page of jobs newest first (by its "Posted …" labels) keeps its first page; while
  that page is unchanged there is no new job and the read stops after it, closing nothing. The lane figures count
  each data center's searches, pages and how many listed newest first.

### Consequences

- Good, because the Workday boards with IT jobs are read every 10 to 25 minutes instead of hours apart.
- Good, because the requests of a lane stop for minutes after a check instead of meeting the next one.
- Bad, because wd1 and wd5 still check many first requests: those boards take several tries.
- Bad, because a job filed under a location value the facets did not have shows up within 6 hours, not at once.

## More information

The live panel shows each data center's requests, bot checks and rest. `GETAFJOB_SOURCE_COOKIES` keeps Workday's
cookies for a measured trial; off by default.
