-- Planner queries (#36, ADR 0016).

-- name: PlanUsers :many
-- System role: active users whose autopilot applies on its own (not off, not paused, with a daily limit).
SELECT u.id
FROM users u
JOIN autonomy_settings s ON s.user_id = u.id
WHERE u.disabled_at IS NULL AND s.level IN ('approve', 'autonomous') AND (s.paused_at IS NULL OR s.paused_until <= now()) AND s.daily_limit > 0
ORDER BY u.created_at, u.id;

-- name: ActiveApplicationsCount :one
SELECT count(*)
FROM applications
WHERE user_id = $1 AND state IN ('queued', 'running', 'submitting');

-- name: PlannerCandidates :many
-- What the autopilot may start on its own: first what it can fill in alone, then forms nobody has read, then strong fits
-- with an open question. Of about equal fits the newest goes first: early applications are read. A job that needs an
-- account with the employer only when the user allows one. Misfits and forms behind a bot check never.
SELECT a.job_id, a.score, a.standing
FROM agent_jobs a
WHERE a.user_id = sqlc.arg(user_id) AND NOT a.planned AND a.score >= sqlc.arg(min_score)::smallint
  AND NOT EXISTS (SELECT 1 FROM unnest(sqlc.arg(portals)::text[]) p WHERE a.host = p OR a.host LIKE '%.' || p)
  AND (a.standing IN ('ready', 'unknown') OR a.standing = 'account' AND sqlc.arg(accounts)::boolean
    OR a.standing = 'waiting' AND a.score >= sqlc.arg(strong_score)::smallint)
ORDER BY CASE a.standing WHEN 'ready' THEN 0 WHEN 'waiting' THEN 2 ELSE 1 END, a.score / 5 DESC, a.first_seen DESC, a.score DESC, a.job_id
LIMIT 50;

-- name: PutBackPlanned :execrows
-- Drops planned applications that the autopilot would not choose any more: other wishes, a posting that is gone, a form
-- that turned out not to be for the user or to ask what nobody can answer. One with an open question that was known when it
-- was planned stays. Nothing was sent or started, so nothing is left of them but what the user had marked themselves.
WITH unfit AS (
  SELECT a.id,
    (a.cv_document_id IS NOT NULL OR EXISTS (SELECT 1 FROM application_notes n WHERE n.application_id = a.id)
      OR a.created_at < a.updated_at - interval '1 minute') AS marked
  FROM applications a
  WHERE a.user_id = sqlc.arg(user_id) AND a.state = 'queued' AND a.wanted_at IS NULL AND NOT a.urgent AND NOT a.queue_paused
    AND a.approved_at IS NULL AND a.retries = 0
    AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.application_id = a.id)
    AND EXISTS (SELECT 1 FROM matches m WHERE m.user_id = a.user_id AND m.job_id = a.job_id)
    AND NOT EXISTS (SELECT 1 FROM agent_jobs g WHERE g.user_id = a.user_id AND g.job_id = a.job_id AND g.score >= sqlc.arg(min_score)::smallint
      AND (g.standing IN ('ready', 'unknown') OR g.standing = 'account' AND sqlc.arg(accounts)::boolean
        OR g.standing = 'waiting' AND g.score >= sqlc.arg(strong_score)::smallint
          AND EXISTS (SELECT 1 FROM form_checks c WHERE c.user_id = a.user_id AND c.job_id = a.job_id AND c.checked_at <= a.updated_at)))
  FOR UPDATE OF a SKIP LOCKED
), kept AS (
  UPDATE applications a SET state = 'matched', version = a.version + 1, updated_at = sqlc.arg(now)::timestamptz, start_at = NULL
  FROM unfit WHERE a.id = unfit.id AND unfit.marked
  RETURNING a.id
), noted AS (
  INSERT INTO application_events (application_id, user_id, event, from_state, to_state, actor, at)
  SELECT k.id, sqlc.arg(user_id), 'unplan', 'queued', 'matched', 'worker', sqlc.arg(now)::timestamptz FROM kept k
  RETURNING application_id
), dropped AS (
  DELETE FROM applications a USING unfit WHERE a.id = unfit.id AND NOT unfit.marked
  RETURNING a.id
)
SELECT id FROM unfit;

-- name: PlannerReach :one
-- How many jobs the autopilot could apply to at this score.
SELECT count(*)
FROM agent_jobs a
WHERE a.user_id = sqlc.arg(user_id) AND NOT a.planned AND a.score >= sqlc.arg(min_score)::smallint AND a.standing NOT IN ('misfit', 'blocked')
  AND NOT EXISTS (SELECT 1 FROM unnest(sqlc.arg(portals)::text[]) p WHERE a.host = p OR a.host LIKE '%.' || p);

-- name: PlannerPace :one
-- What the autopilot did and planned for the user: applications it sent, applications that wait for their start, and when
-- the last of them starts or started.
SELECT (SELECT count(*) FROM submit_attempts s JOIN applications a ON a.id = s.application_id
    WHERE s.user_id = sqlc.arg(user_id) AND s.outcome IS DISTINCT FROM 'void' AND a.wanted_at IS NULL)::integer AS sent,
  (SELECT count(*) FROM applications a
    WHERE a.user_id = sqlc.arg(user_id) AND a.state = 'queued' AND a.wanted_at IS NULL AND NOT a.urgent)::integer AS planned,
  coalesce(greatest((SELECT max(coalesce(a.start_at, a.updated_at)) FROM applications a
    WHERE a.user_id = sqlc.arg(user_id) AND a.state = 'queued' AND a.wanted_at IS NULL AND NOT a.urgent),
    (SELECT max(r.leased_at) FROM runs r JOIN applications a ON a.id = r.application_id
    WHERE r.user_id = sqlc.arg(user_id) AND a.wanted_at IS NULL)), 'epoch')::timestamptz AS last_start;

-- name: CompanyOpen :one
-- The user's other applications to the same company that are still on their way.
SELECT count(*) FROM applications a JOIN jobs j ON j.id = a.job_id
WHERE a.user_id = sqlc.arg(user_id) AND a.job_id <> sqlc.arg(job_id) AND a.state IN ('queued', 'running', 'needs_input')
  AND lower(j.company) = lower((SELECT x.company FROM jobs x WHERE x.id = sqlc.arg(job_id)));

-- name: UserPlan :one
SELECT per_month, until FROM user_plans WHERE user_id = $1;

-- name: SetUserPlan :exec
INSERT INTO user_plans (user_id, per_month, until, updated_at) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id) DO UPDATE SET per_month = EXCLUDED.per_month, until = EXCLUDED.until, updated_at = EXCLUDED.updated_at,
  source = 'admin';
