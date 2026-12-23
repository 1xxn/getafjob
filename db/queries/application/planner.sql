-- Planner queries (#36, ADR 0016).

-- name: PlanUsers :many
-- System role: active users whose autopilot applies on its own (not off, not paused, with a daily limit).
SELECT u.id
FROM users u
JOIN autonomy_settings s ON s.user_id = u.id
WHERE u.disabled_at IS NULL AND s.level IN ('approve', 'autonomous') AND s.paused_at IS NULL AND s.daily_limit > 0
ORDER BY u.created_at, u.id;

-- name: ActiveApplicationsCount :one
SELECT count(*)
FROM applications
WHERE user_id = $1 AND state IN ('queued', 'running', 'submitting');

-- name: PlannerCandidates :many
-- Jobs matching the user's criteria, ordered by score descending.
SELECT j.id, m.score
FROM matches m
JOIN jobs j ON j.id = m.job_id
WHERE m.user_id = $1
  AND m.score >= sqlc.arg(min_score)::smallint
  AND m.decision = 'match'
  AND j.status = 'open'
  -- Email applications are never run (#159); the user applies by mail and marks the job.
  AND coalesce(j.apply_url, '') NOT ILIKE 'mailto:%'
  AND NOT EXISTS (
    SELECT 1 FROM applications a
    WHERE a.user_id = $1
      AND a.job_id = j.id
      AND a.state NOT IN ('discovered', 'matched')
  )
ORDER BY m.score DESC, j.id ASC
LIMIT 50;

-- name: PlannerReach :one
-- How many jobs PlannerCandidates could choose from at this score, without its limit (#618).
SELECT count(*)
FROM matches m
JOIN jobs j ON j.id = m.job_id
WHERE m.user_id = $1
  AND m.score >= sqlc.arg(min_score)::smallint
  AND m.decision = 'match'
  AND j.status = 'open'
  AND coalesce(j.apply_url, '') NOT ILIKE 'mailto:%'
  AND NOT EXISTS (
    SELECT 1 FROM applications a
    WHERE a.user_id = $1
      AND a.job_id = j.id
      AND a.state NOT IN ('discovered', 'matched')
  );
