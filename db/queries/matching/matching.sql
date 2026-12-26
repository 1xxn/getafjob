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

-- name: LatestMatchedJob :one
-- The newest job the user has a result for; jobs after it are new to their lists.
SELECT coalesce(max(job_id), 0)::bigint FROM matches WHERE user_id = $1;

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
        OR (b.kind = 'keyword' AND (j.company ILIKE '%' || like_literal(b.pattern) || '%' OR j.title ILIKE '%' || like_literal(b.pattern) || '%' OR word_starts(j.description, b.pattern)))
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
