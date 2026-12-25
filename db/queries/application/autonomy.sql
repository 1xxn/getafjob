-- name: GetSettings :one
-- A pause whose end is reached is over.
SELECT level, min_score, daily_limit, runner_choice, easy_apply_enabled, easy_apply_terms_accepted_at, mandate_at, assist_at, accounts, first_look,
  paused_at, paused_until, coalesce(paused_until <= now(), false)::boolean AS pause_over
FROM autonomy_settings WHERE user_id = $1;

-- name: SaveSettings :exec
INSERT INTO autonomy_settings (user_id, level, min_score, daily_limit, runner_choice, easy_apply_enabled,
  easy_apply_terms_accepted_at, mandate_at, paused_at, paused_until, assist_at, accounts, updated_at, first_look)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT (user_id) DO UPDATE SET
  level = EXCLUDED.level,
  min_score = EXCLUDED.min_score,
  daily_limit = EXCLUDED.daily_limit,
  runner_choice = EXCLUDED.runner_choice,
  easy_apply_enabled = EXCLUDED.easy_apply_enabled,
  easy_apply_terms_accepted_at = EXCLUDED.easy_apply_terms_accepted_at,
  mandate_at = EXCLUDED.mandate_at,
  paused_at = EXCLUDED.paused_at,
  paused_until = EXCLUDED.paused_until,
  assist_at = EXCLUDED.assist_at,
  accounts = EXCLUDED.accounts,
  first_look = EXCLUDED.first_look,
  updated_at = EXCLUDED.updated_at;

-- name: LookedAt :exec
-- The user has looked at one of the first applications.
UPDATE autonomy_settings SET first_look = first_look - 1 WHERE user_id = $1 AND first_look > 0;

-- name: SaveHomeRunnerToken :exec
UPDATE autonomy_settings SET home_runner_token_hash = $2, updated_at = $3 WHERE user_id = $1;

-- name: UserByHomeRunnerToken :one
SELECT user_id FROM autonomy_settings WHERE home_runner_token_hash = $1;

-- name: AskApproval :exec
-- Puts an application on the approval list; a former approval no longer counts.
UPDATE applications SET approval_asked_at = sqlc.arg(at), approval_reasons = sqlc.arg(reasons)::text[], approved_at = NULL
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: ApproveApplication :execrows
UPDATE applications SET approved_at = sqlc.arg(at), version = version + 1, updated_at = sqlc.arg(at)
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND version = sqlc.arg(version)
  AND state IN ('matched', 'queued', 'running', 'needs_input', 'parked', 'failed');

-- name: Approvals :many
SELECT a.id, a.job_id, a.state, a.approval_reasons, a.approval_asked_at::timestamptz AS asked_at, j.title, j.company,
  coalesce(m.score, 0)::smallint AS score, a.cv_document_id
FROM applications a JOIN jobs j ON j.id = a.job_id
LEFT JOIN matches m ON m.user_id = a.user_id AND m.job_id = a.job_id
WHERE a.user_id = $1 AND a.approval_asked_at IS NOT NULL AND a.approved_at IS NULL
  AND a.state IN ('needs_input', 'parked')
ORDER BY a.approval_asked_at, a.id
LIMIT 200;

-- name: MatchScore :one
SELECT score FROM matches WHERE user_id = $1 AND job_id = $2;

-- name: RunCheckpoints :many
SELECT step, page, url, data FROM run_checkpoints WHERE run_id = $1 AND user_id = $2 ORDER BY id;

-- name: SubmitsSince :one
SELECT count(*) FROM submit_attempts WHERE user_id = $1 AND started_at >= $2 AND outcome IS DISTINCT FROM 'void';

-- name: SentSince :one
-- Applications that count against a plan: the form took them. One on its way counts for the hour it may take, so that
-- a plan cannot be overdrawn; one that failed, is unclear or was undone never counts.
SELECT count(*) FROM submit_attempts WHERE user_id = $1 AND started_at >= sqlc.arg(since)
  AND (outcome = 'submitted' OR (outcome IS NULL AND started_at > sqlc.arg(under_way)));

-- name: RunAdapter :one
SELECT adapter FROM runs WHERE id = $1 AND user_id = $2;

-- name: SetRunAdapter :exec
UPDATE runs SET adapter = $3 WHERE id = $1 AND user_id = $2;

-- name: AdapterSubmits :one
-- System role: finished submits through an ATS adapter since a time (all users), and how many of them the form did
-- not take or left unclear.
SELECT count(*) AS submits, count(*) FILTER (WHERE s.outcome IN ('unknown', 'not_sent')) AS failed
FROM submit_attempts s
WHERE s.started_at >= $2 AND s.finished_at IS NOT NULL AND s.outcome <> 'void'
  AND EXISTS (SELECT 1 FROM runs r WHERE r.application_id = s.application_id AND r.adapter = $1);

-- name: ResolutionIDs :many
-- The values the server found for questions of an application; a run may only use these as "resolved#<id>".
SELECT id FROM answer_resolutions WHERE application_id = $1 AND user_id = $2;

-- name: NavRows :many
-- The applications the navigation counts, with a pending review, the reason of the last stop and whether it is tried
-- again on its own; the counting rule lives in application.NavCounts.Count.
SELECT a.state, (a.approval_asked_at IS NOT NULL AND a.approved_at IS NULL)::bool AS review,
  (a.retry_at IS NOT NULL)::bool AS retrying,
  COALESCE(CASE WHEN a.state IN ('parked', 'failed') THEN (SELECT coalesce(e.detail->>'reason', e.detail->>'guard')
    FROM application_events e WHERE e.application_id = a.id AND e.to_state = a.state ORDER BY e.id DESC LIMIT 1) END, '')::text AS reason
FROM applications a
WHERE a.user_id = $1 AND (a.state IN ('needs_input', 'parked', 'failed', 'submit_unknown', 'running', 'submitting', 'offer')
  OR a.state = 'interview' AND NOT EXISTS (SELECT FROM application_notes n WHERE n.application_id = a.id AND n.interview_at IS NOT NULL));
