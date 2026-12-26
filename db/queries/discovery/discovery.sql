-- name: StartRun :one
INSERT INTO crawl_runs (started_at, sources, watch) VALUES ($1, $2, sqlc.arg(watch)) RETURNING id;

-- name: FinishRun :exec
UPDATE crawl_runs SET finished_at = $2, stats = $3, errors = $4 WHERE id = $1;

-- name: LatestJobID :one
-- The newest job of the index; the jobs a watch pass adds come after it.
SELECT coalesce(max(id), 0)::bigint FROM jobs;

-- name: LatestCrawlRun :one
SELECT id, started_at, finished_at, sources, stats, errors
FROM crawl_runs
WHERE finished_at IS NOT NULL AND NOT watch
ORDER BY id DESC
LIMIT 1;

-- name: LatestCrawlStart :one
-- When the newest full crawl started, finished or not.
SELECT started_at FROM crawl_runs WHERE NOT watch ORDER BY id DESC LIMIT 1;

-- name: ActiveCrawlRun :one
SELECT id, started_at, sources, progress
FROM crawl_runs
WHERE finished_at IS NULL AND NOT watch AND started_at > sqlc.arg(since)::timestamptz
ORDER BY id DESC
LIMIT 1;

-- name: JobByFingerprint :one
SELECT id, title, location, description, content_hash, status, url, alt_urls FROM jobs WHERE fingerprint = $1 FOR UPDATE;

-- name: OpenJobsByMatchKey :many
SELECT id, source, location, url, alt_urls FROM jobs WHERE match_key = $1 AND status = 'open' ORDER BY id;

-- name: InsertJob :one
INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, location, workplace, url, apply_url,
                  description, posted, salary_min, salary_max, salary_currency, content_hash, first_seen, last_seen,
                  posted_at, found_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12,
        sqlc.narg(salary_min)::integer, sqlc.narg(salary_max)::integer,
        coalesce(nullif(sqlc.narg(salary_currency)::text, ''), 'EUR'),
        $13, $14, $14, sqlc.narg(posted_at)::timestamptz, $3)
RETURNING id;

-- name: UpdateJob :exec
-- Empty fields keep the stored value, except apply_url on a merge (the job-board link would be wrong).
UPDATE jobs
SET fingerprint  = sqlc.arg(fingerprint),
    match_key    = sqlc.arg(match_key),
    source       = sqlc.arg(source),
    external_id  = sqlc.arg(external_id),
    company      = coalesce(nullif(sqlc.arg(company)::text, ''), company),
    title        = sqlc.arg(title),
    location     = sqlc.arg(location),
    workplace    = coalesce(nullif(sqlc.arg(workplace)::text, ''), workplace),
    url          = sqlc.arg(url),
    apply_url    = CASE WHEN sqlc.arg(merge)::bool THEN sqlc.arg(apply_url)::text
                        ELSE coalesce(nullif(sqlc.arg(apply_url)::text, ''), apply_url) END,
    alt_urls     = sqlc.arg(alt_urls)::text[],
    description  = coalesce(nullif(sqlc.arg(description)::text, ''), description),
    posted       = coalesce(sqlc.narg(posted)::date, posted),
    salary_min   = coalesce(sqlc.narg(salary_min)::integer, salary_min),
    salary_max   = coalesce(sqlc.narg(salary_max)::integer, salary_max),
    salary_currency = coalesce(nullif(sqlc.arg(salary_currency)::text, ''), salary_currency, 'EUR'),
    content_hash = sqlc.arg(content_hash),
    last_seen    = sqlc.arg(last_seen),
    status       = 'open',
    closed_at    = NULL
WHERE id = sqlc.arg(id);

-- name: LockMatchKey :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(match_key)::text, 0));

-- name: InsertSnapshot :exec
INSERT INTO job_snapshots (job_id, crawl_run, change, title, location, content_hash, diff, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: OpenJobsOfSources :many
SELECT id, fingerprint, source, last_seen FROM jobs WHERE status = 'open' AND source = ANY(sqlc.arg(sources)::text[]);

-- name: StaleImportedJobs :many
SELECT id, fingerprint, url, last_seen FROM jobs
WHERE status = 'open' AND (source LIKE 'import:%' OR source LIKE 'browser:%') AND last_seen < sqlc.arg(seen_before)
ORDER BY last_seen, id
LIMIT sqlc.arg(max_rows);

-- name: CloseJob :one
UPDATE jobs SET status = 'closed', closed_at = $2 WHERE id = $1 AND status = 'open'
RETURNING title, location, content_hash;

-- name: DescribedJobs :many
SELECT fingerprint FROM jobs WHERE fingerprint = ANY(sqlc.arg(fingerprints)::text[]) AND description <> '';

-- name: UpsertBoard :one
-- Keeps enabled and crawl state; refreshes name and config. A board the URL index found first becomes a catalog
-- board, so it keeps the catalog's place before enumerated tenants (#694): on a fresh instance the index is read
-- before the catalog is imported.
INSERT INTO boards (ats, slug, company, config, origin) VALUES ($1, $2, $3, $4, 'admin')
ON CONFLICT (ats, slug) DO UPDATE SET company = EXCLUDED.company, config = EXCLUDED.config,
  origin = CASE WHEN boards.origin = 'enumerated' THEN 'admin' ELSE boards.origin END
RETURNING (xmax = 0)::bool AS inserted;

-- name: EnabledBoards :many
SELECT id, ats, slug, company, config, coalesce(etag, '')::text AS etag, coalesce(last_modified, '')::text AS last_modified,
       it_state
FROM boards WHERE enabled ORDER BY id;

-- name: ITBoards :many
-- Enabled boards with IT jobs: read in every crawl.
SELECT id, ats, slug, company, config, coalesce(etag, '')::text AS etag, coalesce(last_modified, '')::text AS last_modified,
       it_state, it_jobs, failures, memo
FROM boards WHERE enabled AND it_state = 'it' ORDER BY id;

-- name: DueBoards :many
-- Enabled boards without IT jobs that are due at now, at most max_per_system per system and slow_max per lane of a slow
-- system (a Workday data center, #802): of each new ones first, among them those that open jobs link to (a hint of jobs in
-- the region), then the catalog and admin boards before enumerated tenants (#694). Systems take turns. part ''
-- takes every system, 'slow' only the slow ones, any other only the others.
WITH linked AS (
  SELECT DISTINCT
         CASE WHEN host LIKE '%.myworkdayjobs.com' OR host LIKE '%.myworkdaysite.com' THEN 'workday:' || host
              WHEN host IN ('boards.greenhouse.io', 'job-boards.greenhouse.io', 'boards.eu.greenhouse.io',
                            'job-boards.eu.greenhouse.io') THEN 'greenhouse:' || seg1
              WHEN host = 'apply.workable.com' THEN 'workable:' || seg1
              WHEN host = 'jobs.ashbyhq.com' THEN 'ashby:' || seg1
              WHEN host IN ('jobs.lever.co', 'jobs.eu.lever.co') THEN 'lever:' || seg1
              WHEN host IN ('jobs.smartrecruiters.com', 'careers.smartrecruiters.com') THEN 'smartrecruiters:' || seg1
              WHEN host = 'join.com' AND seg1 = 'companies' THEN 'join:' || seg2
              WHEN host LIKE '%.teamtailor.com' THEN 'teamtailor:' || split_part(host, '.', 1)
              WHEN host LIKE '%.jobs.personio.de' OR host LIKE '%.jobs.personio.com' THEN 'personio:' || split_part(host, '.', 1)
              WHEN host LIKE '%.recruitee.com' THEN 'recruitee:' || split_part(host, '.', 1)
              WHEN host LIKE '%.softgarden.io' THEN 'softgarden:' || split_part(host, '.', 1)
         END AS key
  FROM (SELECT lower(substring(u FROM '^https?://([^/:?#]+)')) AS host,
               lower(substring(u FROM '^https?://[^/]+/([^/?#]+)')) AS seg1,
               lower(substring(u FROM '^https?://[^/]+/[^/?#]+/([^/?#]+)')) AS seg2
        FROM jobs, unnest(array[url, apply_url] || alt_urls) AS u
        WHERE status = 'open' AND u IS NOT NULL) AS links
)
SELECT id, ats, slug, company, config, etag, last_modified, it_state, it_jobs, failures, memo
FROM (SELECT b.id, b.ats, b.slug, b.company, b.config, coalesce(b.etag, '')::text AS etag,
             coalesce(b.last_modified, '')::text AS last_modified, b.it_state, b.it_jobs, b.failures, b.next_check_at,
             b.memo,
             b.origin = 'enumerated' AS enumerated,
             row_number() OVER (PARTITION BY CASE WHEN b.ats = 'workday'
                                                  THEN substring(lower(b.config->>'host') FROM '(wd[0-9]+)\.myworkday')
                                                  ELSE b.ats END
                                ORDER BY b.next_check_at NULLS FIRST, l.key IS NULL, b.origin = 'enumerated', b.id) AS n
      FROM boards AS b
      LEFT JOIN linked AS l ON l.key = CASE WHEN b.ats = 'workday' THEN 'workday:' || lower(b.config->>'host')
                                            ELSE b.ats || ':' || lower(b.slug) END
      WHERE b.enabled AND b.it_state <> 'it' AND (b.next_check_at IS NULL OR b.next_check_at <= sqlc.arg(now))
        AND (sqlc.arg(part)::text = '' OR (b.ats = ANY(sqlc.arg(slow)::text[])) = (sqlc.arg(part)::text = 'slow'))) due
WHERE n <= CASE WHEN ats = ANY(sqlc.arg(slow)::text[]) THEN sqlc.arg(slow_max)::bigint
                ELSE sqlc.arg(max_per_system)::bigint END
ORDER BY n, next_check_at NULLS FIRST, enumerated, id
LIMIT sqlc.arg(max_rows);

-- name: TouchSkipped :many
UPDATE skipped_postings SET seen_at = sqlc.arg(at) WHERE fingerprint = ANY(sqlc.arg(fingerprints)::text[])
RETURNING fingerprint;

-- name: InsertSkipped :exec
INSERT INTO skipped_postings (fingerprint, seen_at)
SELECT DISTINCT unnest(sqlc.arg(fingerprints)::text[]), sqlc.arg(at)::timestamptz
ON CONFLICT (fingerprint) DO UPDATE SET seen_at = EXCLUDED.seen_at;

-- name: ForgetSkipped :exec
DELETE FROM skipped_postings WHERE seen_at < sqlc.arg(before);

-- name: TouchOpenJobs :many
UPDATE jobs SET last_seen = sqlc.arg(at) WHERE fingerprint = ANY(sqlc.arg(fingerprints)::text[]) AND status = 'open'
RETURNING fingerprint;

-- name: BoardCandidates :many
-- Open job-board hits of companies whose own board was not looked for recently, newest first.
SELECT company, title, url, apply_url, match_key
FROM jobs j
WHERE j.status = 'open'
  AND split_part(j.source, ':', 1) = ANY(sqlc.arg(aggregators)::text[])
  AND split_part(j.match_key, '|', 1) <> ''
  AND NOT EXISTS (SELECT 1 FROM board_checks c
                  WHERE c.company_key = split_part(j.match_key, '|', 1) AND c.recheck_at > sqlc.arg(now))
ORDER BY j.first_seen DESC, j.id
LIMIT sqlc.arg(max_rows);

-- name: BoardBySlug :one
SELECT id FROM boards WHERE ats = sqlc.arg(ats) AND lower(slug) = lower(sqlc.arg(slug)::text) ORDER BY id LIMIT 1;

-- name: InsertDiscoveredBoard :one
INSERT INTO boards (ats, slug, company, config, origin) VALUES ($1, $2, $3, $4, 'discovered')
ON CONFLICT (ats, slug) DO NOTHING
RETURNING id;

-- name: RecordBoardCheck :exec
INSERT INTO board_checks (company_key, checked_at, recheck_at, result, board_id) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (company_key) DO UPDATE
SET checked_at = EXCLUDED.checked_at, recheck_at = EXCLUDED.recheck_at, result = EXCLUDED.result,
    board_id = EXCLUDED.board_id;

-- name: SaveBoardState :exec
-- A failed fetch keeps the validators of the last good one; a gone board loses them. A board deferred (not read for
-- want of a turn, #802) keeps when it was read last and its last error.
UPDATE boards
SET last_crawled_at = CASE WHEN sqlc.arg(deferred)::boolean THEN last_crawled_at ELSE sqlc.arg(at) END,
    it_state        = sqlc.arg(it_state)::text,
    it_jobs         = sqlc.arg(it_jobs)::integer,
    failures        = sqlc.arg(failures)::smallint,
    next_check_at   = sqlc.narg(next_check_at)::timestamptz,
    last_error      = CASE WHEN sqlc.arg(deferred)::boolean THEN last_error
                           ELSE nullif(sqlc.arg(last_error)::text, '') END,
    company         = CASE WHEN sqlc.arg(company)::text <> ''
                            AND (boards.company = '' OR lower(boards.company) = lower(replace(replace(boards.slug, '-', ' '), '_', ' ')))
                           THEN sqlc.arg(company)::text
                           ELSE boards.company END,
    etag            = CASE WHEN sqlc.arg(it_state)::text = 'gone' THEN NULL
                           WHEN sqlc.arg(last_error)::text = '' THEN nullif(sqlc.arg(etag)::text, '') ELSE etag END,
    last_modified   = CASE WHEN sqlc.arg(it_state)::text = 'gone' THEN NULL
                           WHEN sqlc.arg(last_error)::text = '' THEN nullif(sqlc.arg(last_modified)::text, '')
                           ELSE last_modified END,
    new_at          = CASE WHEN sqlc.arg(found_new)::boolean THEN sqlc.arg(at) ELSE new_at END,
    memo            = CASE WHEN sqlc.arg(it_state)::text = 'gone' THEN NULL
                           ELSE coalesce(sqlc.narg(memo)::jsonb, memo) END
WHERE id = sqlc.arg(id);

-- name: WatchBoards :many
-- Enabled boards with IT jobs a watch pass reads: busy ones (a new job since busy_since) and those not read since
-- due_before, longest unread first, a busy one busy_lead_seconds ahead of its turn, so every board comes up in turn and
-- busy ones more often. A board no pass read yet counts from its last crawl (#802). At most per_lane boards of one lane:
-- a system, or a Workday data center; its boards share its request gap.
WITH listed AS (
  SELECT id, ats, slug, company, config, etag, last_modified, memo,
         coalesce(watched_at, last_crawled_at) AS read_at,
         coalesce(new_at > sqlc.arg(busy_since)::timestamptz, false) AS busy,
         CASE WHEN ats = 'workday'
              THEN coalesce('workday:' || substring(lower(config->>'host') FROM '(wd[0-9]+)\.myworkday'), 'workday')
              ELSE ats END AS lane
  FROM boards
  WHERE enabled AND it_state = 'it'
), turns AS (
  SELECT id, ats, slug, company, config, etag, last_modified, memo, lane,
         CASE WHEN busy THEN read_at - make_interval(secs => sqlc.arg(busy_lead_seconds)::float8)
              ELSE read_at END AS turn_at
  FROM listed
  WHERE busy OR read_at IS NULL OR read_at <= sqlc.arg(due_before)::timestamptz
), laned AS (
  SELECT *, row_number() OVER (PARTITION BY lane ORDER BY turn_at NULLS FIRST, id) AS nth
  FROM turns
)
SELECT id, ats, slug, company, config, coalesce(etag, '')::text AS etag, coalesce(last_modified, '')::text AS last_modified,
       memo
FROM laned
WHERE nth <= sqlc.arg(per_lane)::bigint
ORDER BY turn_at NULLS FIRST, id
LIMIT sqlc.arg(max_rows);

-- name: SaveWatched :exec
-- A failed read keeps the validators of the last good one.
UPDATE boards
SET watched_at    = sqlc.arg(at),
    new_at        = CASE WHEN sqlc.arg(found_new)::boolean THEN sqlc.arg(at) ELSE new_at END,
    etag          = CASE WHEN sqlc.arg(failed)::boolean THEN etag ELSE nullif(sqlc.arg(etag)::text, '') END,
    last_modified = CASE WHEN sqlc.arg(failed)::boolean THEN last_modified
                         ELSE nullif(sqlc.arg(last_modified)::text, '') END,
    memo          = coalesce(sqlc.narg(memo)::jsonb, memo)
WHERE id = sqlc.arg(id);

-- name: CountBoardReads :exec
-- The reads of a pass in the figures per day. Sources without IT jobs count only when somebody added them by hand.
INSERT INTO board_days (board_id, day, reads, failed, jobs, error)
SELECT b.id, sqlc.arg(day)::date, 1, (r.error <> '')::int, b.it_jobs, left(r.error, 200)
FROM (SELECT unnest(sqlc.arg(ids)::bigint[]) AS id, unnest(sqlc.arg(errors)::text[]) AS error) r
JOIN boards b ON b.id = r.id
WHERE b.it_state = 'it' OR b.origin = 'admin'
ON CONFLICT (board_id, day) DO UPDATE
SET reads  = board_days.reads + 1,
    failed = board_days.failed + EXCLUDED.failed,
    jobs   = EXCLUDED.jobs,
    error  = CASE WHEN EXCLUDED.error <> '' THEN EXCLUDED.error ELSE board_days.error END;

-- name: ForgetBoardDays :exec
DELETE FROM board_days WHERE day < sqlc.arg(before)::date;

-- name: InsertCoverageReport :exec
INSERT INTO coverage_reports (url, host, channel, outcome, job_id, reported_at)
VALUES ($1, $2, $3, $4, sqlc.narg(job_id), $5);

-- name: CoverageCounts :many
-- Reports since a point in time per channel and outcome.
SELECT channel, outcome, count(*)::bigint AS n
FROM coverage_reports
WHERE reported_at >= $1
GROUP BY channel, outcome;

-- name: CoverageMissedHosts :many
-- Hosts of the reports getafjob did not know or could not read, per channel, most frequent first.
SELECT channel, host, count(*)::bigint AS n
FROM coverage_reports
WHERE reported_at >= $1 AND outcome IN ('new', 'unreadable')
GROUP BY channel, host
ORDER BY channel, n DESC, host;

-- name: InsertEnumeratedBoards :execrows
-- Boards from a URL index (#677); a board known under any spelling of its slug stays as it is.
INSERT INTO boards (ats, slug, config, origin)
SELECT b.ats, b.slug, b.config::jsonb, 'enumerated'
FROM (SELECT unnest(sqlc.arg(ats)::text[]) AS ats, unnest(sqlc.arg(slugs)::text[]) AS slug,
             unnest(sqlc.arg(configs)::text[]) AS config) AS b
WHERE NOT EXISTS (SELECT 1 FROM boards o WHERE o.ats = b.ats AND lower(o.slug) = lower(b.slug))
ON CONFLICT (ats, slug) DO NOTHING;

-- name: ClearTenantCounts :exec
DELETE FROM ats_tenants;

-- name: InsertTenantCounts :exec
INSERT INTO ats_tenants (system, supported, tenants, crawl, counted_at)
SELECT unnest(sqlc.arg(systems)::text[]), unnest(sqlc.arg(supported)::boolean[]), unnest(sqlc.arg(tenants)::bigint[]),
       sqlc.arg(crawl)::text, sqlc.arg(counted_at)::timestamptz;

-- name: TenantCrawl :one
SELECT coalesce(max(crawl), '')::text FROM ats_tenants;

-- name: SiteListRelease :one
SELECT coalesce((SELECT release FROM site_lists WHERE list = sqlc.arg(list)::text), '')::text;

-- name: SaveSiteListRelease :exec
INSERT INTO site_lists (list, release, read_at) VALUES ($1, $2, $3)
ON CONFLICT (list) DO UPDATE SET release = EXCLUDED.release, read_at = EXCLUDED.read_at;

-- name: InsertCareerSites :execrows
-- Sites of a list release (#680); a known site stays as it is.
INSERT INTO career_sites (domain, company, list, added_at)
SELECT s.domain, s.company, sqlc.arg(list)::text, sqlc.arg(added_at)::timestamptz
FROM (SELECT unnest(sqlc.arg(domains)::text[]) AS domain, unnest(sqlc.arg(companies)::text[]) AS company) AS s
ON CONFLICT (domain) DO NOTHING;

-- name: DueCareerSites :many
SELECT domain, company FROM career_sites
WHERE next_check_at IS NULL OR next_check_at <= sqlc.arg(now)::timestamptz
ORDER BY next_check_at NULLS FIRST, added_at, domain
LIMIT sqlc.arg(max_sites);

-- name: RecordSiteCheck :exec
UPDATE career_sites
SET result = sqlc.arg(result)::text, checked_at = sqlc.arg(checked_at)::timestamptz,
    next_check_at = sqlc.arg(next_check_at)::timestamptz
WHERE domain = sqlc.arg(domain)::text;

-- name: SaveRunProgress :exec
UPDATE crawl_runs SET progress = sqlc.arg(progress) WHERE id = sqlc.arg(id);

