-- name: GetPreferences :one
SELECT * FROM notify_preferences
WHERE user_id = $1;

-- name: UpsertPreferences :exec
INSERT INTO notify_preferences (
    user_id, email_enabled, email_needs_input, email_approvals, email_search_alerts, email_daily_summary,
    email_address, webpush_enabled,
    ntfy_enabled, ntfy_url, ntfy_topic, ntfy_token,
    daily_summary_enabled, daily_summary_time,
    quiet_hours_enabled, quiet_hours_start, quiet_hours_end,
    new_jobs, email_new_jobs, email_weekly, email_news,
    created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6,
    $7, $8,
    $9, $10, $11, $12,
    $13, $14,
    $15, $16, $17,
    $19, $20, $21, $22,
    $18, $18
)
ON CONFLICT (user_id) DO UPDATE SET
    email_enabled = EXCLUDED.email_enabled,
    email_needs_input = EXCLUDED.email_needs_input,
    email_approvals = EXCLUDED.email_approvals,
    email_search_alerts = EXCLUDED.email_search_alerts,
    email_daily_summary = EXCLUDED.email_daily_summary,
    email_address = EXCLUDED.email_address,
    webpush_enabled = EXCLUDED.webpush_enabled,
    ntfy_enabled = EXCLUDED.ntfy_enabled,
    ntfy_url = EXCLUDED.ntfy_url,
    ntfy_topic = EXCLUDED.ntfy_topic,
    ntfy_token = EXCLUDED.ntfy_token,
    daily_summary_enabled = EXCLUDED.daily_summary_enabled,
    daily_summary_time = EXCLUDED.daily_summary_time,
    quiet_hours_enabled = EXCLUDED.quiet_hours_enabled,
    quiet_hours_start = EXCLUDED.quiet_hours_start,
    quiet_hours_end = EXCLUDED.quiet_hours_end,
    new_jobs = EXCLUDED.new_jobs,
    email_new_jobs = EXCLUDED.email_new_jobs,
    email_weekly = EXCLUDED.email_weekly,
    email_news = EXCLUDED.email_news,
    updated_at = EXCLUDED.updated_at;

-- name: ListEnabledDailySummaryUsers :many
SELECT np.*, u.email AS user_email
FROM notify_preferences np
JOIN users u ON u.id = np.user_id
WHERE np.daily_summary_enabled = true OR np.email_daily_summary = true;

-- name: UpdateLastSummaryAt :exec
UPDATE notify_preferences
SET last_summary_at = $2, updated_at = $2
WHERE user_id = $1;

-- name: GetUserEmail :one
SELECT email FROM users WHERE id = $1;

-- name: CountSubmissionsSince :one
SELECT count(*)::bigint
FROM submit_attempts
WHERE user_id = $1 AND started_at >= $2;

-- name: CountNeedsInputApplications :one
-- Applications with an open question, a check or a sign-in, also after the browser has closed.
SELECT count(*)::bigint
FROM applications a
WHERE a.user_id = $1 AND NOT (a.approval_asked_at IS NOT NULL AND a.approved_at IS NULL) AND (a.state = 'needs_input'
  OR a.state = 'parked' AND (SELECT e.detail->>'reason' FROM application_events e
    WHERE e.application_id = a.id AND e.to_state = 'parked' ORDER BY e.id DESC LIMIT 1) ~ '^(waiting for your answers|check:|account:|handoff window closed)');

-- name: CountOpenMails :one
-- Mails that wait for a word of the user: which application they belong to, or whether they mean what they seem to.
SELECT count(*)::bigint
FROM mail_messages
WHERE user_id = $1 AND NOT outgoing AND is_read AND folder = 'inbox' AND kind <> 'other'
  AND (unsure OR application_id IS NULL AND NOT code_waits AND kind <> 'code');

-- name: CountPendingApprovals :one
SELECT count(*)::bigint
FROM applications
WHERE user_id = $1 AND approval_asked_at IS NOT NULL AND approved_at IS NULL AND state IN ('needs_input', 'parked');

-- name: CountNewFitsSince :one
SELECT count(*)::bigint
FROM matches m
JOIN jobs j ON j.id = m.job_id
WHERE m.user_id = $1 AND m.decision = 'match' AND j.status = 'open' AND j.first_seen >= sqlc.arg(since);

-- name: CategoryCountsSince :many
SELECT kind AS category, count(*)::bigint AS count
FROM mail_messages
WHERE user_id = $1 AND created_at >= $2 AND NOT outgoing AND is_read AND folder = 'inbox' AND application_id IS NOT NULL
GROUP BY kind;

-- name: GetUserLocale :one
SELECT locale FROM users WHERE id = $1;

-- name: Activity :many
SELECT x.id, x.kind, x.state, x.application_id, x.title, x.company, x.at FROM (
  SELECT e.id::text AS id, 'state'::text AS kind, e.to_state AS state, e.application_id, j.title, j.company, e.at
  FROM application_events e
  JOIN applications a ON a.id = e.application_id
  JOIN jobs j ON j.id = a.job_id
  WHERE e.user_id = sqlc.arg(user_id) AND e.to_state = ANY(sqlc.arg(states)::text[]) AND e.from_state <> e.to_state
    AND e.at < sqlc.arg(before)
    -- A park that only waits for the approval (asked right before), that the user did or that requeues an answer at once is no news.
    AND NOT (e.to_state = 'parked' AND coalesce(e.detail->>'reason', '') IN ('waiting for your approval', 'parked by user', 'answered without active session'))
  UNION ALL
  -- What a mail did to the application is a state change already; the others are news of their own.
  SELECT s.id::text, 'mail'::text, s.kind, s.application_id, j.title, j.company, s.at
  FROM mail_messages s
  JOIN applications a ON a.id = s.application_id
  JOIN jobs j ON j.id = a.job_id
  WHERE s.user_id = sqlc.arg(user_id) AND s.at < sqlc.arg(before) AND NOT s.outgoing AND s.is_read AND s.folder = 'inbox'
    AND s.state = '' AND s.kind IN ('received', 'rejection', 'invitation', 'question', 'offer')
) x
ORDER BY x.at DESC, x.id DESC
LIMIT sqlc.arg(lim);

-- name: CountActivitySince :one
SELECT ((SELECT count(*) FROM application_events e
         WHERE e.user_id = sqlc.arg(user_id) AND e.to_state = ANY(sqlc.arg(states)::text[]) AND e.from_state <> e.to_state
           AND e.at > sqlc.arg(since)
           AND NOT (e.to_state = 'parked' AND coalesce(e.detail->>'reason', '') IN ('waiting for your approval', 'parked by user', 'answered without active session')))
      + (SELECT count(*) FROM mail_messages s WHERE s.user_id = sqlc.arg(user_id) AND s.at > sqlc.arg(since) AND NOT s.outgoing
           AND s.is_read AND s.folder = 'inbox' AND s.application_id IS NOT NULL AND s.state = ''
           AND s.kind IN ('received', 'rejection', 'invitation', 'question', 'offer')))::bigint;

-- name: GetSeenAt :one
SELECT seen_at FROM notify_reads WHERE user_id = $1;

-- name: SetSeenAt :exec
INSERT INTO notify_reads (user_id, seen_at) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET seen_at = GREATEST(notify_reads.seen_at, EXCLUDED.seen_at);

-- name: EnqueuePendingEmail :exec
INSERT INTO notify_email_pending (user_id, kind, title, body, url, created_at)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: ListDueEmailPending :many
WITH due AS (
    SELECT np.user_id, np.kind
    FROM notify_email_pending np
    GROUP BY np.user_id, np.kind
    HAVING MIN(np.created_at) <= sqlc.arg(ready_before)
)
SELECT p.id, p.user_id, p.kind, p.title, p.body, p.url, p.created_at
FROM notify_email_pending p
JOIN due g ON g.user_id = p.user_id AND g.kind = p.kind
LEFT JOIN notify_email_sent s ON s.user_id = p.user_id AND s.kind = p.kind
WHERE s.sent_at IS NULL OR s.sent_at <= sqlc.arg(ready_before)
ORDER BY p.user_id, p.kind, p.created_at, p.id;

-- name: DeletePendingEmailUpTo :exec
DELETE FROM notify_email_pending
WHERE user_id = $1 AND kind = $2 AND id <= $3;

-- name: UpsertEmailSent :exec
INSERT INTO notify_email_sent (user_id, kind, sent_at)
VALUES ($1, $2, $3)
ON CONFLICT (user_id, kind) DO UPDATE SET
    sent_at = GREATEST(notify_email_sent.sent_at, EXCLUDED.sent_at);

-- name: ClaimEmail :execrows
INSERT INTO notify_email_sent (user_id, kind, sent_at)
SELECT sqlc.arg(user_id), sqlc.arg(kind), sqlc.arg(sent_at)
WHERE NOT EXISTS (SELECT 1 FROM notify_email_pending p WHERE p.user_id = sqlc.arg(user_id) AND p.kind = sqlc.arg(kind))
ON CONFLICT (user_id, kind) DO UPDATE SET sent_at = EXCLUDED.sent_at WHERE notify_email_sent.sent_at <= sqlc.arg(before);

-- name: NewJobsThrough :one
-- The newest job the user's alerts on new jobs covered (#717); 0: none yet.
SELECT coalesce((SELECT through FROM notify_new_jobs WHERE user_id = $1), 0)::bigint;

-- name: SaveNewJobsThrough :exec
INSERT INTO notify_new_jobs (user_id, through) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET through = greatest(notify_new_jobs.through, EXCLUDED.through);

-- name: NewUsers :many
-- Who works for the operator is no customer.
SELECT u.id, u.created_at, a.mandate_at, coalesce(p.email_news, true)::boolean AS news
FROM users u
LEFT JOIN autonomy_settings a ON a.user_id = u.id
LEFT JOIN notify_preferences p ON p.user_id = u.id
WHERE u.disabled_at IS NULL AND u.role = 'user' AND u.created_at >= $1
ORDER BY u.created_at;

-- name: WeeklyUsers :many
-- Without settings of their own users get the report.
SELECT u.id FROM users u
LEFT JOIN notify_preferences p ON p.user_id = u.id
LEFT JOIN notify_email_sent s ON s.user_id = u.id AND s.kind = 'weekly'
WHERE u.disabled_at IS NULL AND coalesce(p.email_weekly, true) AND (s.sent_at IS NULL OR s.sent_at <= sqlc.arg(since)::timestamptz)
  AND (EXISTS (SELECT 1 FROM autonomy_settings a WHERE a.user_id = u.id AND a.level <> 'suggest' AND a.paused_at IS NULL)
    OR EXISTS (SELECT 1 FROM submit_attempts t WHERE t.user_id = u.id AND t.started_at >= sqlc.arg(since)::timestamptz));

-- name: WeekStats :one
SELECT
  (SELECT count(*) FROM submit_attempts t WHERE t.user_id = sqlc.arg(user_id) AND t.started_at >= sqlc.arg(since) AND t.outcome = 'submitted')::bigint AS sent,
  (SELECT count(DISTINCT e.application_id) FROM application_events e WHERE e.user_id = sqlc.arg(user_id) AND e.at >= sqlc.arg(since)
    AND e.from_state <> e.to_state AND e.to_state = 'confirmed')::bigint AS confirmed,
  (SELECT count(DISTINCT e.application_id) FROM application_events e WHERE e.user_id = sqlc.arg(user_id) AND e.at >= sqlc.arg(since)
    AND e.from_state <> e.to_state AND e.to_state = 'interview')::bigint AS invited,
  (SELECT count(DISTINCT e.application_id) FROM application_events e WHERE e.user_id = sqlc.arg(user_id) AND e.at >= sqlc.arg(since)
    AND e.from_state <> e.to_state AND e.to_state = 'rejected')::bigint AS declined;
