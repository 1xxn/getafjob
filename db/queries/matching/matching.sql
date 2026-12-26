-- name: OpenJobsPage :many
-- elsewhere is only filled for postings that say "Remote" and no more: where the company's other open jobs are.
SELECT j.id, j.company, j.title, j.location, j.workplace, j.description,
  coalesce(j.salary_min, 0)::integer AS salary_min,
  coalesce(j.salary_max, 0)::integer AS salary_max,
  j.salary_currency, j.posted, j.first_seen,
  (CASE WHEN j.location ~* '^\W*((fully|100 ?%?) )?(remote|home ?office)?\W*$' THEN ARRAY(
    SELECT o.location FROM jobs o WHERE o.status = 'open' AND lower(o.company) = lower(j.company) AND o.id <> j.id
    ORDER BY o.id DESC LIMIT 40) ELSE '{}' END)::text[] AS elsewhere
FROM jobs j
WHERE j.status = 'open' AND j.id > $1 ORDER BY j.id LIMIT $2;

-- name: SaveMatches :exec
-- Rows that did not change keep their computed_at, so unchanged results cost no write.
INSERT INTO matches (user_id, job_id, score, decision, reasons, rules, computed_at)
SELECT sqlc.arg(user_id)::uuid, r.job_id, r.score, r.decision, r.reasons, sqlc.arg(rules)::integer, sqlc.arg(computed_at)::timestamptz
FROM jsonb_to_recordset(sqlc.arg(results)::jsonb) AS r (job_id bigint, score smallint, decision text, reasons jsonb)
ON CONFLICT (user_id, job_id) DO UPDATE SET score = EXCLUDED.score, decision = EXCLUDED.decision,
  reasons = EXCLUDED.reasons, rules = EXCLUDED.rules, computed_at = EXCLUDED.computed_at
WHERE (matches.score, matches.decision, matches.reasons, matches.rules)
  IS DISTINCT FROM (EXCLUDED.score, EXCLUDED.decision, EXCLUDED.reasons, EXCLUDED.rules);

-- name: ListMatches :many
-- One page of the user's open jobs, ordered by criteria; total counts all hits of the filter.
SELECT j.id, j.title, j.company, j.location, j.workplace, j.posted, j.first_seen,
  coalesce(j.salary_min, 0)::integer AS salary_min,
  coalesce(j.salary_max, 0)::integer AS salary_max,
  j.salary_currency, j.source, j.url, j.apply_url, m.score, m.decision,
  EXISTS (
    SELECT 1 FROM user_blocklist b
    WHERE b.user_id = m.user_id
      AND (
        (b.kind = 'company' AND j.company ILIKE '%' || like_literal(b.pattern) || '%')
        OR (b.kind = 'keyword' AND (j.company ILIKE '%' || like_literal(b.pattern) || '%' OR j.title ILIKE '%' || like_literal(b.pattern) || '%' OR j.description ILIKE '%' || like_literal(b.pattern) || '%'))
      )
  ) AS blocked,
  count(*) OVER () AS total
FROM matches m JOIN jobs j ON j.id = m.job_id
WHERE m.user_id = sqlc.arg(user_id) AND j.status = 'open'
  AND (cardinality(sqlc.arg(decisions)::text[]) = 0 OR m.decision = ANY (sqlc.arg(decisions)::text[]))
  AND (sqlc.arg(workplace)::text = '' OR j.workplace = sqlc.arg(workplace)::text)
  AND (sqlc.arg(location)::text = '' OR j.location ILIKE '%' || sqlc.arg(location)::text || '%')
  AND (sqlc.arg(source)::text = '' OR j.source = sqlc.arg(source)::text)
  AND (NOT sqlc.arg(saved_only)::boolean OR EXISTS (SELECT 1 FROM applications a
    WHERE a.user_id = m.user_id AND a.job_id = j.id AND a.state = 'matched'))
  -- What the user hid or left out stays out of every list.
  AND NOT EXISTS (SELECT 1 FROM applications a WHERE a.user_id = m.user_id AND a.job_id = j.id AND a.state = 'skipped')
  -- The minimum salary is in EUR: only jobs that state a salary in EUR pass it.
  AND (sqlc.arg(min_salary)::integer = 0 OR (coalesce(j.salary_currency, 'EUR') = 'EUR'
    AND coalesce(j.salary_max, j.salary_min, 0) >= sqlc.arg(min_salary)::integer))
  -- A job appeared on its posting date when that is older than the day it was found, else when it was found
  -- (matching.Item.Appeared).
  AND (sqlc.arg(freshness_days)::integer = 0 OR CASE WHEN j.posted < (j.first_seen AT TIME ZONE 'UTC')::date THEN j.posted::timestamp AT TIME ZONE 'UTC' ELSE j.first_seen END >= (now() - (sqlc.arg(freshness_days)::text || ' days')::interval))
  AND (sqlc.arg(after_job)::bigint = 0 OR j.id > sqlc.arg(after_job)::bigint)
  AND m.score >= sqlc.arg(min_score)::integer
  AND (sqlc.narg(seen_after)::timestamptz IS NULL OR j.first_seen > sqlc.narg(seen_after)::timestamptz)
  AND (sqlc.narg(seen_before)::timestamptz IS NULL OR j.first_seen <= sqlc.narg(seen_before)::timestamptz)
  AND (sqlc.arg(query)::text = '' OR j.search @@ (websearch_to_tsquery('simple', sqlc.arg(query)::text)
    || websearch_to_tsquery('english', sqlc.arg(query)::text) || websearch_to_tsquery('german', sqlc.arg(query)::text)))
  AND (
    CASE WHEN sqlc.arg(show_blocked)::boolean THEN
      EXISTS (
        SELECT 1 FROM user_blocklist b
        WHERE b.user_id = m.user_id
          AND (
            (b.kind = 'company' AND j.company ILIKE '%' || like_literal(b.pattern) || '%')
            OR (b.kind = 'keyword' AND (j.company ILIKE '%' || like_literal(b.pattern) || '%' OR j.title ILIKE '%' || like_literal(b.pattern) || '%' OR j.description ILIKE '%' || like_literal(b.pattern) || '%'))
          )
      )
    ELSE
      NOT EXISTS (
        SELECT 1 FROM user_blocklist b
        WHERE b.user_id = m.user_id
          AND (
            (b.kind = 'company' AND j.company ILIKE '%' || like_literal(b.pattern) || '%')
            OR (b.kind = 'keyword' AND (j.company ILIKE '%' || like_literal(b.pattern) || '%' OR j.title ILIKE '%' || like_literal(b.pattern) || '%' OR j.description ILIKE '%' || like_literal(b.pattern) || '%'))
          )
      )
    END
  )
  -- portal_hosts set: only jobs with an application form (no mailto, apply page not on one of these job boards).
  AND (cardinality(sqlc.arg(portal_hosts)::text[]) = 0 OR (
    j.apply_url NOT ILIKE 'mailto:%' AND NOT EXISTS (
      SELECT 1 FROM unnest(sqlc.arg(portal_hosts)::text[]) p,
        LATERAL (SELECT rtrim(lower(substring(coalesce(nullif(trim(j.apply_url), ''), j.url)
          FROM '^[A-Za-z][A-Za-z0-9+.-]*://(?:[^@/?#]*@)?([^/:?#]+)')), '.') AS host) x
      WHERE x.host = p OR x.host LIKE '%.' || p)))
ORDER BY
  CASE WHEN sqlc.arg(sort)::text = 'newest' THEN CASE WHEN j.posted < (j.first_seen AT TIME ZONE 'UTC')::date THEN j.posted::timestamp AT TIME ZONE 'UTC' ELSE j.first_seen END END DESC NULLS LAST,
  CASE WHEN sqlc.arg(sort)::text = 'salary' THEN coalesce(j.salary_max, j.salary_min, 0) END DESC NULLS LAST,
  CASE WHEN sqlc.arg(sort)::text = 'company' THEN lower(j.company) END ASC,
  CASE WHEN sqlc.arg(sort)::text = 'match' OR sqlc.arg(sort)::text = '' THEN m.score END DESC,
  j.id DESC
LIMIT sqlc.arg(page_size)::integer OFFSET sqlc.arg(page_offset)::integer;

-- name: LatestMatchedJob :one
-- The newest job the user has a result for; jobs after it are new to their lists.
SELECT coalesce(max(job_id), 0)::bigint FROM matches WHERE user_id = $1;

-- name: MatchCounts :many
SELECT m.decision, count(*)::bigint AS n FROM matches m JOIN jobs j ON j.id = m.job_id
WHERE m.user_id = $1 AND j.status = 'open'
  AND NOT EXISTS (
    SELECT 1 FROM user_blocklist b
    WHERE b.user_id = m.user_id
      AND (
        (b.kind = 'company' AND j.company ILIKE '%' || like_literal(b.pattern) || '%')
        OR (b.kind = 'keyword' AND (j.company ILIKE '%' || like_literal(b.pattern) || '%' OR j.title ILIKE '%' || like_literal(b.pattern) || '%' OR j.description ILIKE '%' || like_literal(b.pattern) || '%'))
      )
  )
GROUP BY m.decision;

-- name: BlockedCount :one
SELECT count(*)::bigint AS n FROM matches m JOIN jobs j ON j.id = m.job_id
WHERE m.user_id = $1 AND j.status = 'open'
  AND EXISTS (
    SELECT 1 FROM user_blocklist b
    WHERE b.user_id = m.user_id
      AND (
        (b.kind = 'company' AND j.company ILIKE '%' || like_literal(b.pattern) || '%')
        OR (b.kind = 'keyword' AND (j.company ILIKE '%' || like_literal(b.pattern) || '%' OR j.title ILIKE '%' || like_literal(b.pattern) || '%' OR j.description ILIKE '%' || like_literal(b.pattern) || '%'))
      )
  );

-- name: GetMatch :one
SELECT j.id, j.title, j.company, j.location, j.workplace, j.posted, j.first_seen, j.description, j.url,
  j.apply_url, j.status,
  coalesce(j.salary_min, 0)::integer AS salary_min,
  coalesce(j.salary_max, 0)::integer AS salary_max,
  j.salary_currency, j.source, m.score, m.decision, m.reasons, m.computed_at,
  EXISTS (
    SELECT 1 FROM user_blocklist b
    WHERE b.user_id = m.user_id
      AND (
        (b.kind = 'company' AND j.company ILIKE '%' || like_literal(b.pattern) || '%')
        OR (b.kind = 'keyword' AND (j.company ILIKE '%' || like_literal(b.pattern) || '%' OR j.title ILIKE '%' || like_literal(b.pattern) || '%' OR j.description ILIKE '%' || like_literal(b.pattern) || '%'))
      )
  ) AS blocked
FROM matches m JOIN jobs j ON j.id = m.job_id WHERE m.user_id = $1 AND j.id = $2;

-- name: UserMatches :many
SELECT j.id, j.title, j.company, j.location, j.workplace, m.score, m.decision, m.reasons, m.computed_at
FROM matches m JOIN jobs j ON j.id = m.job_id
WHERE m.user_id = $1
ORDER BY m.score DESC, j.id DESC;

-- name: ListBlocklist :many
SELECT id, user_id, kind, pattern, created_at
FROM user_blocklist
WHERE user_id = $1
ORDER BY created_at DESC, id DESC;

-- name: InsertBlocklist :exec
INSERT INTO user_blocklist (user_id, kind, pattern)
VALUES ($1, $2, $3)
ON CONFLICT (user_id, kind, pattern) DO NOTHING;

-- name: DeleteBlocklist :exec
DELETE FROM user_blocklist
WHERE user_id = $1 AND id = $2;

-- name: DeleteBlocklistByPattern :exec
DELETE FROM user_blocklist
WHERE user_id = $1 AND kind = $2 AND lower(pattern) = lower($3);

-- name: RatedJobs :many
-- The jobs the user rated by an own action (#502): skipped (negative), or bookmarked, queued, approved or applied
-- to (positive). Applications the planner queued count only once the user acted on them; skips of a writing
-- suggestion say nothing about the job.
SELECT j.id, j.company, j.title, j.location, j.workplace, j.description,
  coalesce(j.salary_min, 0)::integer AS salary_min,
  coalesce(j.salary_max, 0)::integer AS salary_max,
  j.salary_currency, j.posted, j.first_seen, (a.state <> 'skipped')::boolean AS liked
FROM applications a JOIN jobs j ON j.id = a.job_id
WHERE a.user_id = sqlc.arg(user_id) AND (
  (a.state = 'skipped' AND EXISTS (SELECT 1 FROM application_events e WHERE e.application_id = a.id
    AND e.actor = 'user' AND e.event = 'skip' AND coalesce(e.detail ->> 'reason', '') <> 'assist_rejected'))
  OR (a.state <> 'skipped' AND (a.state = 'matched' OR EXISTS (SELECT 1 FROM application_events e
    WHERE e.application_id = a.id AND e.actor = 'user' AND e.event IN ('queue', 'requeue', 'approve', 'submitted')))))
ORDER BY a.updated_at DESC, a.id
LIMIT sqlc.arg(max_rows);

-- name: StaleRatings :one
-- System role: whether an open job still has a rating by older rules.
SELECT EXISTS (SELECT 1 FROM matches m JOIN jobs j ON j.id = m.job_id WHERE m.rules < sqlc.arg(rules)::integer AND j.status = 'open');
