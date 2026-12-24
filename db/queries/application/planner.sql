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
-- Jobs the autopilot can apply to on its own: best fit first, of equal ones the newest. The title has to be one the user
-- looks for or close to one: a posting that only reads like the profile is for them to pick. OFFSET 0 keeps the host from
-- being cut out of the address again for every portal.
SELECT j.id, m.score
FROM matches m
JOIN jobs j ON j.id = m.job_id
LEFT JOIN autonomy_settings s ON s.user_id = m.user_id
CROSS JOIN LATERAL (SELECT lower(coalesce(substring(coalesce(nullif(j.apply_url, ''), j.url) from '^[a-zA-Z]+://([^/:?#]+)'), '')) AS host OFFSET 0) h
WHERE m.user_id = $1
  AND m.score >= sqlc.arg(min_score)::smallint
  AND m.decision = 'match'
  AND NOT m.reasons @> '[{"code": "title.none"}]'
  AND j.status = 'open'
  -- Applications by mail are never run (#159). Pages of job boards show the posting without a form, LinkedIn and
  -- Indeed take one only through Easy Apply: a run there would end without an application.
  AND coalesce(j.apply_url, '') NOT ILIKE 'mailto:%'
  AND NOT EXISTS (SELECT 1 FROM unnest(sqlc.arg(portals)::text[]) p WHERE h.host = p OR h.host LIKE '%.' || p)
  AND (coalesce(s.easy_apply_enabled, false) OR h.host !~ '(^|\.)(linkedin|indeed)\.com$')
  AND NOT EXISTS (
    SELECT 1 FROM applications a
    WHERE a.user_id = $1
      AND a.job_id = j.id
      AND a.state NOT IN ('discovered', 'matched')
  )
ORDER BY m.score DESC, j.first_seen DESC, j.id
LIMIT 50;

-- name: PlannerReach :one
-- How many jobs PlannerCandidates could choose from at this score, without its limit (#618).
SELECT count(*)
FROM matches m
JOIN jobs j ON j.id = m.job_id
LEFT JOIN autonomy_settings s ON s.user_id = m.user_id
CROSS JOIN LATERAL (SELECT lower(coalesce(substring(coalesce(nullif(j.apply_url, ''), j.url) from '^[a-zA-Z]+://([^/:?#]+)'), '')) AS host OFFSET 0) h
WHERE m.user_id = $1
  AND m.score >= sqlc.arg(min_score)::smallint
  AND m.decision = 'match'
  AND NOT m.reasons @> '[{"code": "title.none"}]'
  AND j.status = 'open'
  -- Applications by mail are never run (#159). Pages of job boards show the posting without a form, LinkedIn and
  -- Indeed take one only through Easy Apply: a run there would end without an application.
  AND coalesce(j.apply_url, '') NOT ILIKE 'mailto:%'
  AND NOT EXISTS (SELECT 1 FROM unnest(sqlc.arg(portals)::text[]) p WHERE h.host = p OR h.host LIKE '%.' || p)
  AND (coalesce(s.easy_apply_enabled, false) OR h.host !~ '(^|\.)(linkedin|indeed)\.com$')
  AND NOT EXISTS (
    SELECT 1 FROM applications a
    WHERE a.user_id = $1
      AND a.job_id = j.id
      AND a.state NOT IN ('discovered', 'matched')
  );

-- name: CompanyOpen :one
-- The user's other applications to the same company that are still on their way.
SELECT count(*) FROM applications a JOIN jobs j ON j.id = a.job_id
WHERE a.user_id = sqlc.arg(user_id) AND a.job_id <> sqlc.arg(job_id) AND a.state IN ('queued', 'running', 'needs_input')
  AND lower(j.company) = lower((SELECT x.company FROM jobs x WHERE x.id = sqlc.arg(job_id)));

-- name: UserPlan :one
SELECT per_month, until FROM user_plans WHERE user_id = $1;

-- name: SetUserPlan :exec
INSERT INTO user_plans (user_id, per_month, until, updated_at) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id) DO UPDATE SET per_month = EXCLUDED.per_month, until = EXCLUDED.until, updated_at = EXCLUDED.updated_at;
