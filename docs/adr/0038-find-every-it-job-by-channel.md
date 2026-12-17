# 0038. Find every IT job: discovery by channel

- Status: accepted
- Date: 2026-12-03
- Deciders: maintainer

## Context and problem statement

A search like "Platform Engineer" should find at least what Google for Jobs shows, and more. getafjob reads 140
listed company boards (mostly US and international tech firms), 13 applicant tracking systems (ATS), four job
boards and, when the operator switches them on, LinkedIn, Indeed and Glassdoor with three result pages per query.
The Bundesagentur source runs only with the users' titles and only when a city is set; board discovery checks 30
companies per run. Ordinary companies with IT jobs, careers portals on German systems (d.vinci, rexx, onlyfy,
Umantis, BITE, Concludis, HR4YOU), public employers, Austria and Switzerland are mostly missing. How does getafjob
find every IT job in DACH?

## Decision drivers

- Completeness for the user's searches comes first. One main user, on an instance that others can use too.
- No free list of all companies with their websites exists, and most companies have no IT job: walking every
  company costs millions of requests per pass from one IP (#620).
- Every posting online sits in one of a few channels: an ATS tenant, a careers page with schema.org JobPosting
  markup (what Google for Jobs reads), a public job board, a job portal.
- [0015](0015-humans-handle-checks-no-disguise.md) stays: no disguise, no way around bot checks.

## Considered options

1. Walk a list of all DACH companies and scan each for a careers page.
2. Cover the channels: find where jobs live, then read what has IT jobs.
3. Buy a job data feed.

## Decision outcome

Chosen option: 2, with company lists as one input among others.

- **Measure first.** The user reports a job found elsewhere by its link. getafjob says whether it knew the job,
  adds it, and records which channel should have found it. Coverage is the share known before the report; every
  miss names the gap.
- **Portals list everything.** LinkedIn, XING and StepStone read the public listings of the users' searches to the
  last page each portal serves, for Germany, Austria, Switzerland and remote, within a time budget per crawl. They
  are on by default. Indeed and Glassdoor answer every crawler with a bot check (#571), so they stay off (0015);
  their jobs come in by link (#674) or from the page the user has open, through the browser extension (#686). The
  extension sends only the job markup; a JobPosting the server reads itself wins, and a page from the browser
  ranks below every other source and never changes a job the index holds. Applying on a portal stays with the user
  (login, 0015); a company board found for the same job replaces the portal copy (the existing merge).
- **One board registry.** Every board getafjob knows (listed, discovered, enumerated) has a state: has IT jobs
  (read every crawl), no IT jobs (checked weekly), gone. Budgets per crawl and per host replace the fixed 30 checks
  per discovery run. From registry boards only IT jobs in Germany, Austria or Switzerland, or remote and open to
  them, are stored, decided by the title dictionary and the location at ingest, so non-IT companies with IT jobs
  are covered without filling the index; only such jobs make a board "has IT jobs", so a US-only board is checked
  weekly (maintainer decision 2026-12-03).
- **ATS tenants.** The tenants of the supported systems come from the public Common Crawl URL index (hosts like
  `*.jobs.personio.de`, paths like `jobs.lever.co/<slug>`). The same index counts the tenants of systems without
  an adapter; the adapters for DACH systems follow that order. The index is read from data.commoncrawl.org with
  range requests (a binary search in `cluster.idx`, then only the blocks of each system), once per monthly crawl.
- **Public job boards.** The Bundesagentur by IT occupation for all of Germany, the boards of Austria (AMS) and
  Switzerland (job-room.ch), public employers (interamt.de, service.bund.de).
- **Careers pages.** Domains with JobPosting markup (Web Data Commons, from Common Crawl) and DACH companies with
  a website (Wikidata) lead to careers pages that embed a known system (a registry board) or carry the markup (a
  careers page source).
- **Politeness.** At most one request per second per site (the registrable domain: job systems give each tenant a
  host of its own and limit requests per address across all of them), back off on 429 and 5xx for the whole site,
  and a host that shows a bot check is not retried and stays off for an hour (#694). A site that answers 429 gets
  a slower gap of its own (15 seconds, doubled per further 429 up to 2 minutes, shorter again with every answer);
  requests that would queue longer than 4 minutes wait for the next crawl. Requests state their language where
  the parser expects one (Workday, Eightfold: English), as browsers do; the User-Agent always names getafjob.
  Company websites are read only where their robots.txt allows it (#680).
- **Not done:** following job-board apply redirects (Arbeitnow's `/apply` counts as an apply click there, #621),
  getting past bot checks (Himalayas job pages), buying data.

### Consequences

- Good, because coverage becomes a number, and each miss says which channel to build.
- Good, because companies are found through their jobs, not through a list that does not exist.
- Bad, because the registry grows to tens of thousands of boards; checks must be cheap and spread over time.
- Bad, because the public datasets lag by weeks to months; board discovery from job-board hits keeps finding new
  tenants in between.
- Neutral, because portals are read through public listings only; a portal that blocks stays off without retries.

## More information

Epic: #673 (coverage check #674, portals #675, registry #676, ATS tenants #677, DACH adapters #678, public job
boards #679, careers pages #680, browser extension #686). Replaces the follow-up of #621. Relates to #620 (shared egress IP).

Due boards beyond a crawl's budget are read between crawls, a batch at a time with the same limits per system and
host, so a new index read is covered within hours (#754). Every background job on the crawl queue steps aside for a
waiting crawl (#752).
