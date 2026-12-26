-- name: CreateApplication :one
INSERT INTO applications (user_id, job_id, state, created_at, updated_at) VALUES ($1, $2, $3, $4, $4)
ON CONFLICT (user_id, job_id) DO UPDATE SET user_id = EXCLUDED.user_id
RETURNING id;

-- name: GetApplication :one
-- attempted: a submit that went out or may have; one that certainly sent nothing (void) does not count.
-- handed_over: the user had the browser of the last run.
SELECT id, job_id, state, version, updated_at, approval_asked_at, approval_reasons, approved_at, cv_document_id,
  wanted_at, urgent, retries, retry_at, place_at,
  EXISTS (SELECT 1 FROM submit_attempts s WHERE s.application_id = applications.id
    AND s.outcome IS DISTINCT FROM 'void')::boolean AS attempted,
  EXISTS (SELECT 1 FROM application_events e WHERE e.application_id = applications.id AND e.event = 'answer'
    AND e.id > coalesce((SELECT max(x.id) FROM application_events x WHERE x.application_id = applications.id
      AND x.event = 'start'), 0))::boolean AS handed_over
FROM applications WHERE applications.id = $1 AND applications.user_id = $2;

-- name: GetApplicationByJob :one
SELECT id, job_id, state, version, updated_at, approval_asked_at, approval_reasons, approved_at, cv_document_id,
  wanted_at, urgent, retries, retry_at, place_at,
  EXISTS (SELECT 1 FROM submit_attempts s WHERE s.application_id = applications.id
    AND s.outcome IS DISTINCT FROM 'void')::boolean AS attempted,
  EXISTS (SELECT 1 FROM application_events e WHERE e.application_id = applications.id AND e.event = 'answer'
    AND e.id > coalesce((SELECT max(x.id) FROM application_events x WHERE x.application_id = applications.id
      AND x.event = 'start'), 0))::boolean AS handed_over
FROM applications WHERE applications.job_id = $1 AND applications.user_id = $2;

-- name: SetCvDocument :execrows
UPDATE applications SET cv_document_id = sqlc.narg(cv_document_id)::uuid, updated_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: SetJobCvDocument :one
INSERT INTO applications (user_id, job_id, state, cv_document_id, created_at, updated_at)
VALUES ($1, $2, 'matched', sqlc.narg(cv_document_id)::uuid, sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz)
ON CONFLICT (user_id, job_id) DO UPDATE SET cv_document_id = EXCLUDED.cv_document_id, updated_at = EXCLUDED.updated_at
RETURNING id;

-- name: SetState :execrows
UPDATE applications SET state = sqlc.arg(to_state), version = version + 1, updated_at = sqlc.arg(at),
  handoff_until = sqlc.narg(handoff_until), handoff_warned = false, urgent = sqlc.arg(urgent),
  retries = sqlc.arg(retries), retry_at = sqlc.narg(retry_at), start_at = sqlc.narg(start_at),
  wanted_at = coalesce(sqlc.narg(wanted_at)::timestamptz, wanted_at),
  place_at = CASE sqlc.arg(place)::text WHEN 'keep' THEN place_at WHEN 'take' THEN coalesce(place_at, sqlc.arg(at)) END
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND state = sqlc.arg(from_state) AND version = sqlc.arg(version);

-- name: InsertEvent :exec
INSERT INTO application_events (application_id, user_id, event, from_state, to_state, actor, detail, at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: InsertSubmitAttempt :execrows
-- One attempt per application. An attempt that certainly sent nothing (void) makes room for the next;
-- any other makes this insert nothing.
INSERT INTO submit_attempts (application_id, user_id, started_at) VALUES ($1, $2, $3)
ON CONFLICT (application_id) DO UPDATE SET started_at = EXCLUDED.started_at, outcome = NULL, finished_at = NULL
WHERE submit_attempts.outcome = 'void';

-- name: FinishSubmitAttempt :exec
UPDATE submit_attempts SET outcome = $3, finished_at = $4 WHERE application_id = $1 AND user_id = $2;

-- name: Events :many
SELECT event, from_state, to_state, actor, detail, at FROM application_events
WHERE application_id = $1 AND user_id = $2 ORDER BY id;

-- name: SameJobStates :many
-- The user's applications for the same job reached through other sources (same match key).
SELECT a.state FROM applications a JOIN jobs j ON j.id = a.job_id
WHERE a.user_id = sqlc.arg(user_id) AND a.job_id <> sqlc.arg(job_id)
  AND j.match_key = (SELECT x.match_key FROM jobs x WHERE x.id = sqlc.arg(job_id));

-- name: CompanySubmits :many
SELECT s.started_at FROM submit_attempts s JOIN applications a ON a.id = s.application_id JOIN jobs j ON j.id = a.job_id
WHERE a.user_id = sqlc.arg(user_id) AND s.outcome IS DISTINCT FROM 'void' AND lower(j.company) = lower((SELECT x.company FROM jobs x WHERE x.id = sqlc.arg(job_id)));

-- name: HardSkipped :one
-- Whether matching filtered the job out for the user (a hard reason such as an excluded title). A job they chose
-- themselves all the same is theirs to choose.
SELECT (EXISTS (SELECT 1 FROM matches m WHERE m.user_id = $1 AND m.job_id = $2 AND m.decision = 'skip' AND m.reasons @> '[{"hard": true}]')
  AND NOT EXISTS (SELECT 1 FROM applications a WHERE a.user_id = $1 AND a.job_id = $2 AND a.wanted_at IS NOT NULL))::boolean;

-- name: JobClosed :one
-- Whether the posting is gone, so a run would find no form.
SELECT (status <> 'open')::boolean FROM jobs WHERE id = $1;

-- name: RetryDue :many
-- System role: stopped applications whose next automatic try is due.
SELECT id, user_id FROM applications
WHERE retry_at IS NOT NULL AND retry_at <= sqlc.arg(now)::timestamptz AND state IN ('parked', 'failed')
ORDER BY retry_at LIMIT 500;

-- name: WaitingQuestions :many
-- The user's applications whose last run asked something, with the questions and, when parked, the reason.
SELECT a.id, a.job_id, a.state, a.updated_at, a.handoff_until, j.title, j.company, e.detail AS asked,
  coalesce((SELECT p.detail->>'reason' FROM application_events p
    WHERE p.application_id = a.id AND p.to_state = 'parked' ORDER BY p.id DESC LIMIT 1), '')::text AS reason
FROM applications a
JOIN jobs j ON j.id = a.job_id
CROSS JOIN LATERAL (SELECT x.detail FROM application_events x
  WHERE x.application_id = a.id AND x.event = 'ask' ORDER BY x.id DESC LIMIT 1) e
WHERE a.user_id = $1 AND a.state IN ('needs_input', 'parked')
ORDER BY a.updated_at, a.id;

-- name: StaleSubmitting :many
-- System role: applications that have been submitting for too long (the run died).
SELECT id, user_id FROM applications WHERE state = 'submitting' AND updated_at < $1 ORDER BY updated_at LIMIT 500;

-- name: HandoffsDue :many
-- System role: waiting applications whose handoff window ends before the given time.
SELECT id, user_id, handoff_until, handoff_warned FROM applications
WHERE state = 'needs_input' AND handoff_until IS NOT NULL AND handoff_until < $1 ORDER BY handoff_until LIMIT 500;

-- name: MarkHandoffWarned :execrows
UPDATE applications SET handoff_warned = true WHERE id = $1 AND user_id = $2 AND state = 'needs_input' AND NOT handoff_warned;

-- name: LeaseCandidate :one
-- System role: the queued application whose run starts next. What a user picked or resumed (urgent) goes first, one at a
-- time per user and up to express_limit an hour; beyond that, and for all others, the users take turns: fewest working
-- runs, then the longest time since the last one, then their queue order. A run that waits for its user holds nobody up:
-- neither the user's other applications on the host nor their turn.
-- Every run keeps a pace: per user one on a host at a time with a gap in between, and over all users the limits of the
-- system it goes to (systems; any other host: host_parallel). Runs on a user's own computer (user_id) keep only the first.
-- Where a system looks at the address (systems, device), the user's computer sends while it was there since away: preferred
-- goes from the server otherwise, only never does. The extension in the user's browser (by_extension) can send only to the
-- systems it asks the browser for: a form on their own hosts, or one of Greenhouse whose own address is known. A user can also have everything sent from there.
-- What nobody chose also keeps the user's daily limit, and an autopilot that is off or paused starts only what the user
-- chose or approved; what the autopilot chose waits while its rating is older than rules. Without a place in the user's plan, or for an account that may not send, nothing starts. A planned
-- application waits for its time. A portal run (LinkedIn, Indeed: the user's session cookies) always waits while the same
-- user has an active run on that portal or leased one within the portal gap.
-- turn holds what is the same for all applications of a user.
WITH turn AS MATERIALIZED (
  SELECT w.user_id, r.last_at, r.active, r.picked, r.express,
    ((s.paused_at IS NULL OR s.paused_until <= sqlc.arg(now)::timestamptz) AND coalesce(s.level, 'suggest') <> 'suggest') AS on_its_own,
    (SELECT count(*) FROM submit_attempts sa WHERE sa.user_id = w.user_id AND sa.outcome IS DISTINCT FROM 'void'
      AND sa.started_at >= sqlc.arg(now)::timestamptz - interval '24 hours') < coalesce(s.daily_limit, 10) AS day_left,
    coalesce(s.runner_choice, 'server') = 'home_runner' AS all_home,
    EXISTS (SELECT 1 FROM devices d WHERE d.user_id = w.user_id AND NOT d.paused AND d.seen_at > sqlc.arg(away)::timestamptz AND d.kind = 'program') AS program,
    EXISTS (SELECT 1 FROM devices d WHERE d.user_id = w.user_id AND NOT d.paused AND d.seen_at > sqlc.arg(away)::timestamptz AND d.kind = 'extension') AS extension
  FROM (SELECT DISTINCT v.user_id FROM applications v WHERE v.state = 'queued' AND NOT v.queue_paused AND v.place_at IS NOT NULL
      AND (v.urgent OR v.start_at IS NULL OR v.start_at <= sqlc.arg(now)::timestamptz)
      AND (sqlc.narg(user_id)::uuid IS NULL OR v.user_id = sqlc.narg(user_id)::uuid)) w
  LEFT JOIN autonomy_settings s ON s.user_id = w.user_id
  CROSS JOIN LATERAL (SELECT max(b.leased_at) AS last_at,
      count(*) FILTER (WHERE b.busy) AS active, count(*) FILTER (WHERE b.busy AND b.picked) AS picked,
      count(*) FILTER (WHERE b.picked AND b.leased_at > sqlc.arg(now)::timestamptz - interval '1 hour') AS express
    FROM (SELECT x.leased_at, x.picked, (x.finished_at IS NULL AND x.expires_at > sqlc.arg(now)::timestamptz AND y.state <> 'needs_input') AS busy
      FROM runs x JOIN applications y ON y.id = x.application_id
      WHERE x.user_id = w.user_id AND x.leased_at > sqlc.arg(now)::timestamptz - interval '24 hours') b) r
  WHERE may_send(w.user_id) AND (coalesce(s.runner_choice, 'server') = 'server' OR sqlc.arg(home)::boolean AND s.runner_choice = 'home_runner')
)
SELECT a.id, a.user_id, a.job_id, a.urgent, h.host::text AS host, p.portal::text AS portal, y.name::text AS system,
  j.source, coalesce(nullif(j.apply_url, ''), j.url)::text AS form_url
FROM applications a
JOIN turn u ON u.user_id = a.user_id
JOIN jobs j ON j.id = a.job_id
CROSS JOIN LATERAL (SELECT lower(coalesce(substring(coalesce(nullif(j.apply_url, ''), j.url) from '^[a-zA-Z]+://([^/:?#]+)'), '')) AS host OFFSET 0) h
CROSS JOIN LATERAL (SELECT CASE
    WHEN lower(j.source) = 'linkedin' OR lower(j.source) LIKE 'linkedin:%' OR h.host ~ '(^|\.)linkedin\.com$' THEN 'linkedin'
    WHEN lower(j.source) = 'indeed' OR lower(j.source) LIKE 'indeed:%' OR h.host ~ '(^|\.)indeed\.com$' THEN 'indeed'
    ELSE '' END AS portal) p
CROSS JOIN LATERAL (SELECT coalesce(sqlc.arg(systems)::jsonb->substring(h.host from '[^.]+\.[^.]+$'),
    sqlc.arg(systems)::jsonb->lower(split_part(j.source, ':', 1))) AS found OFFSET 0) z
CROSS JOIN LATERAL (SELECT coalesce(z.found->>'key', h.host)::text AS name,
    coalesce((z.found->>'parallel')::bigint, sqlc.arg(host_parallel)::bigint) AS parallel,
    coalesce(z.found->>'device', '')::text AS device,
    coalesce(((sqlc.arg(systems)::jsonb->substring(h.host from '[^.]+\.[^.]+$'))->>'extension' = 'true'
    OR lower(j.source) LIKE 'greenhouse:%' AND coalesce(nullif(j.apply_url, ''), j.url) ~ '[?&]gh_jid=[0-9]+'), false) AS by_extension,
    sqlc.arg(now)::timestamptz - make_interval(secs => coalesce((z.found->>'gap')::float8, 0) / 1e9) AS gap_start) y
WHERE a.state = 'queued'
  AND NOT a.queue_paused
  AND a.place_at IS NOT NULL
  AND (a.urgent OR a.start_at IS NULL OR a.start_at <= sqlc.arg(now)::timestamptz)
  AND (a.urgent OR a.wanted_at IS NOT NULL OR a.approved_at IS NOT NULL OR u.on_its_own)
  AND (a.urgent OR a.wanted_at IS NOT NULL OR a.approved_at IS NOT NULL OR NOT EXISTS (SELECT 1 FROM matches m
    WHERE m.user_id = a.user_id AND m.job_id = a.job_id AND m.rules < sqlc.arg(rules)::int))
  AND CASE WHEN a.urgent THEN u.picked = 0 ELSE a.wanted_at IS NOT NULL OR u.day_left END
  AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.application_id = a.id AND r.finished_at IS NULL AND r.expires_at > sqlc.arg(now)::timestamptz)
  AND (p.portal = '' OR NOT EXISTS (SELECT 1 FROM runs r WHERE r.user_id = a.user_id AND r.portal = p.portal
      AND ((r.finished_at IS NULL AND r.expires_at > sqlc.arg(now)::timestamptz) OR r.leased_at > sqlc.arg(portal_gap_start)::timestamptz)))
  AND NOT EXISTS (SELECT 1 FROM runs r JOIN applications x ON x.id = r.application_id WHERE r.host = h.host AND r.user_id = a.user_id
    AND ((r.finished_at IS NULL AND r.expires_at > sqlc.arg(now)::timestamptz AND x.state <> 'needs_input') OR r.leased_at > sqlc.arg(gap_start)::timestamptz))
  AND CASE WHEN sqlc.arg(by_extension)::boolean THEN y.device <> '' AND y.by_extension
    WHEN sqlc.arg(home)::boolean THEN u.all_home OR y.device <> ''
    ELSE y.device = '' OR y.device = 'preferred' AND NOT (u.program OR u.extension AND y.by_extension) END
  AND (sqlc.arg(home)::boolean OR (
    NOT EXISTS (SELECT 1 FROM runs r WHERE r.system = y.name AND NOT r.home AND r.leased_at > y.gap_start)
    AND (SELECT count(*) FROM runs r JOIN applications x ON x.id = r.application_id
      WHERE r.system = y.name AND NOT r.home AND r.finished_at IS NULL AND r.expires_at > sqlc.arg(now)::timestamptz
        AND r.leased_at > sqlc.arg(now)::timestamptz - interval '24 hours' AND x.state IN ('queued', 'running', 'submitting')) < y.parallel))
ORDER BY (a.urgent AND u.express < sqlc.arg(express_limit)::bigint) DESC, u.active, u.last_at NULLS FIRST, a.urgent DESC,
  a.queue_pos NULLS LAST, a.id
LIMIT 1
FOR UPDATE OF a SKIP LOCKED;

-- name: InsertRun :one
INSERT INTO runs (application_id, user_id, runner_id, host, token_hash, leased_at, expires_at, portal, system, picked, home, device_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id;

-- name: RunByToken :one
-- System role: the run a token belongs to. For an account that may not send any more the token opens only the report of a
-- submit that is on its way, and so it is for a run on a computer the user has disconnected.
SELECT r.id, r.application_id, r.user_id, r.expires_at, r.finished_at FROM runs r JOIN applications a ON a.id = r.application_id
WHERE r.token_hash = $1 AND (a.state = 'submitting' OR may_send(r.user_id) AND (NOT r.home OR r.device_id IS NOT NULL));

-- name: FinishRun :exec
UPDATE runs SET finished_at = $3, outcome = $4 WHERE id = $1 AND user_id = $2 AND finished_at IS NULL;

-- name: FinishAppRuns :exec
-- Ends the open runs of an application that left the run states, so their tokens stop working.
UPDATE runs SET finished_at = $3, outcome = $4 WHERE application_id = $1 AND user_id = $2 AND finished_at IS NULL;

-- name: InsertCheckpoint :exec
INSERT INTO run_checkpoints (run_id, user_id, step, page, url, data, screenshot, at, sealed) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- name: UnsealedCheckpoints :many
-- System role: steps stored before they were sealed.
SELECT id, user_id, run_id, data FROM run_checkpoints WHERE sealed IS NULL ORDER BY id LIMIT 200;

-- name: SealCheckpoint :exec
UPDATE run_checkpoints SET data = $3, sealed = $4 WHERE id = $1 AND user_id = $2 AND sealed IS NULL;

-- name: PurgeCheckpoints :execrows
-- System role: old steps whose screenshot is gone. What was filled in and sent stays with the application.
DELETE FROM run_checkpoints c USING runs r
WHERE r.id = c.run_id AND c.at < $1 AND c.screenshot = ''
  AND NOT (r.outcome = 'submitted' AND c.step IN ('execute', 'submit', 'verify'));

-- name: RunJob :one
SELECT j.id, j.url, j.apply_url, j.company, j.title, j.location, j.description FROM runs r
JOIN applications a ON a.id = r.application_id JOIN jobs j ON j.id = a.job_id
WHERE r.id = $1 AND r.user_id = $2;

-- name: LockLeases :exec
-- Leases run one at a time, so that two runners never pass the per-host check together.
SELECT pg_advisory_xact_lock(7303470200);

-- name: GetJob :one
SELECT id, source, company, title, location, url, apply_url, description FROM jobs WHERE id = $1;

-- name: ApplicationCheckpoints :many
SELECT c.id, c.run_id, c.step, c.page, c.url, c.data, c.screenshot, c.at, c.sealed
FROM run_checkpoints c JOIN runs r ON r.id = c.run_id
WHERE r.application_id = $1 AND c.user_id = $2
ORDER BY c.id;

-- name: KeptSteps :many
SELECT c.run_id, c.data, c.sealed FROM run_checkpoints c JOIN runs r ON r.id = c.run_id
WHERE r.application_id = $1 AND c.user_id = $2 AND c.step = 'kept' ORDER BY c.id;

-- name: CheckpointScreenshot :one
SELECT c.screenshot
FROM run_checkpoints c JOIN runs r ON r.id = c.run_id
WHERE r.application_id = $1 AND c.id = $2 AND c.user_id = $3;

-- name: ExpiredCheckpointScreenshots :many
-- System role: checkpoint screenshots older than the retention window.
SELECT id, user_id, screenshot FROM run_checkpoints
WHERE screenshot <> '' AND at < $1
ORDER BY at, id
LIMIT 500;

-- name: ClearCheckpointScreenshot :exec
UPDATE run_checkpoints SET screenshot = '' WHERE id = $1 AND user_id = $2;

-- name: UserApplications :many
SELECT a.id, a.job_id, a.state, a.version, a.created_at, a.updated_at,
       a.approval_asked_at, a.approval_reasons, a.approved_at,
       j.company, j.title, j.location, j.url, j.apply_url
FROM applications a
JOIN jobs j ON j.id = a.job_id
WHERE a.user_id = $1
ORDER BY a.created_at DESC;

-- name: UserRunScreenshots :many
SELECT DISTINCT screenshot FROM run_checkpoints
WHERE user_id = $1 AND screenshot <> '';

-- name: GetNotes :one
SELECT id, user_id, application_id, notes, salary_discussed, interview_at, follow_up_at, created_at, updated_at
FROM application_notes
WHERE application_id = $1 AND user_id = $2;

-- name: UpsertNotes :one
INSERT INTO application_notes (id, user_id, application_id, notes, salary_discussed, interview_at, follow_up_at, created_at, updated_at)
VALUES (uuidv7(), $1, $2, $3, $4, sqlc.narg(interview_at)::timestamptz, sqlc.narg(follow_up_at)::timestamptz, sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz)
ON CONFLICT (application_id) DO UPDATE SET
  notes = EXCLUDED.notes,
  salary_discussed = EXCLUDED.salary_discussed,
  interview_at = EXCLUDED.interview_at,
  follow_up_at = EXCLUDED.follow_up_at,
  updated_at = EXCLUDED.updated_at
RETURNING id;

-- name: UserApplicationsWithPipeline :many
SELECT a.id, a.job_id, a.state, a.version, a.created_at, a.updated_at,
       a.approval_asked_at, a.approval_reasons, a.approved_at, a.cv_document_id, a.handoff_until,
       a.wanted_at, a.retry_at, a.start_at, (a.state = 'queued' AND a.place_at IS NULL)::boolean AS no_place,
       j.company, j.title, j.location, j.workplace, j.url, j.apply_url,
       COALESCE(m.score, 0)::integer AS score,
       COALESCE(n.notes, '')::text AS notes,
       COALESCE(n.salary_discussed, '')::text AS salary_discussed,
       n.interview_at, n.follow_up_at
FROM applications a
JOIN jobs j ON j.id = a.job_id
LEFT JOIN matches m ON m.job_id = a.job_id AND m.user_id = a.user_id
LEFT JOIN application_notes n ON n.application_id = a.id AND n.user_id = a.user_id
WHERE a.user_id = $1
ORDER BY a.updated_at DESC;

-- name: SaveBookmark :one
INSERT INTO applications (user_id, job_id, state, created_at, updated_at)
VALUES ($1, $2, 'matched', sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz)
ON CONFLICT (user_id, job_id) DO UPDATE SET updated_at = EXCLUDED.updated_at
RETURNING id, state;

-- name: UnfinishedRuns :many
-- System role: runs without a finish whose application still waits on a runner (running or needs_input).
SELECT r.id, r.application_id, r.user_id, r.leased_at
FROM runs r
JOIN applications a ON a.id = r.application_id
WHERE r.finished_at IS NULL AND a.state IN ('running', 'needs_input')
ORDER BY r.leased_at
LIMIT 500;

-- name: SubmittingRuns :one
-- System role: runs that are sending right now.
SELECT count(*) FROM runs r JOIN applications a ON a.id = r.application_id
WHERE r.finished_at IS NULL AND a.state = 'submitting' AND a.updated_at >= sqlc.arg(since);

-- name: ParkReasons :many
SELECT DISTINCT ON (e.application_id) e.application_id, coalesce(e.detail->>'reason', e.detail->>'guard', '')::text AS reason
FROM application_events e
JOIN applications a ON a.id = e.application_id
WHERE a.user_id = $1 AND a.state IN ('parked', 'failed') AND e.to_state = a.state
ORDER BY e.application_id, e.id DESC;

-- name: SubmitsPerDay :many
SELECT (e.at AT TIME ZONE 'UTC')::date AS day, count(*)::integer AS n
FROM application_events e
WHERE e.user_id = $1 AND e.to_state = 'submitted' AND e.at >= $2
GROUP BY 1
ORDER BY 1;

-- name: Outcomes :many
-- Every application that went out with when the company did what, the newest first.
SELECT a.id, a.state, j.title, j.company, coalesce(j.workplace, '')::text AS workplace, coalesce(m.score, 0)::integer AS score,
  (CASE WHEN j.posted < (j.first_seen AT TIME ZONE 'UTC')::date THEN j.posted::timestamp AT TIME ZONE 'UTC' ELSE j.first_seen END)::timestamptz AS appeared,
  e.sent_at::timestamptz AS sent_at,
  coalesce(e.confirmed_at, '0001-01-01 00:00:00+00')::timestamptz AS confirmed_at, -- Go's zero time: not (yet)
  coalesce(e.invited_at, '0001-01-01 00:00:00+00')::timestamptz AS invited_at,
  coalesce(e.declined_at, '0001-01-01 00:00:00+00')::timestamptz AS declined_at
FROM applications a
JOIN jobs j ON j.id = a.job_id
LEFT JOIN matches m ON m.user_id = a.user_id AND m.job_id = a.job_id
JOIN LATERAL (
  SELECT (min(x.at) FILTER (WHERE x.to_state IN ('submitted', 'confirmed')))::timestamptz AS sent_at,
    (min(x.at) FILTER (WHERE x.to_state = 'confirmed'))::timestamptz AS confirmed_at,
    (min(x.at) FILTER (WHERE x.to_state IN ('interview', 'offer')))::timestamptz AS invited_at,
    (min(x.at) FILTER (WHERE x.to_state = 'rejected'))::timestamptz AS declined_at
  FROM application_events x WHERE x.application_id = a.id
) e ON e.sent_at IS NOT NULL
WHERE a.user_id = $1
ORDER BY e.sent_at DESC;

-- name: StatesByJob :many
SELECT job_id, state FROM applications WHERE user_id = $1 AND job_id = ANY (sqlc.arg(job_ids)::bigint[]);

-- name: AnswerUsage :many
-- How many applications used each answer of the bank (provenance "answer#<id>" in the filled fields).
SELECT substring(f->>'source' from 8)::text AS answer_id, count(DISTINCT r.application_id)::integer AS n
FROM run_checkpoints c
JOIN runs r ON r.id = c.run_id
CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(c.data->'filled') = 'array' THEN c.data->'filled' ELSE '[]'::jsonb END) f
WHERE c.user_id = $1 AND f->>'source' LIKE 'answer#%'
GROUP BY 1;

-- name: ApplicationBriefs :many
SELECT a.id, a.job_id, a.state, j.title, j.company, j.location
FROM applications a JOIN jobs j ON j.id = a.job_id
WHERE a.user_id = $1 AND a.id = ANY (sqlc.arg(ids)::uuid[]);

-- name: QueuedApplications :many
-- The user's queue in the order the runs start.
SELECT a.id, a.job_id, j.title, j.company, a.queue_paused, a.start_at, (a.place_at IS NULL)::boolean AS no_place,
  coalesce(nullif(j.apply_url, ''), j.url)::text AS form_url, j.source
FROM applications a JOIN jobs j ON j.id = a.job_id
WHERE a.user_id = $1 AND a.state = 'queued'
ORDER BY a.queue_pos NULLS LAST, a.id;

-- name: SetQueuePaused :execrows
UPDATE applications SET queue_paused = $3 WHERE user_id = $1 AND id = $2 AND state = 'queued';

-- name: MoveQueued :execrows
-- Swaps the queue position and the planned start of a queued application with its neighbor before (up) or after it.
WITH me AS (
  SELECT m.id, m.queue_pos, m.start_at FROM applications m
  WHERE m.user_id = $1 AND m.id = $2 AND m.state = 'queued' AND m.queue_pos IS NOT NULL
  FOR UPDATE OF m
), nb AS (
  SELECT a.id, a.queue_pos, a.start_at FROM applications a, me
  WHERE a.user_id = $1 AND a.state = 'queued' AND a.queue_pos IS NOT NULL AND a.id <> me.id
    AND CASE WHEN sqlc.arg(up)::bool THEN a.queue_pos <= me.queue_pos ELSE a.queue_pos >= me.queue_pos END
  ORDER BY CASE WHEN sqlc.arg(up)::bool THEN -a.queue_pos ELSE a.queue_pos END, a.id
  LIMIT 1
  FOR UPDATE OF a
)
UPDATE applications a SET queue_pos = CASE WHEN a.id = me.id THEN nb.queue_pos ELSE me.queue_pos END,
  start_at = CASE WHEN a.id = me.id THEN nb.start_at ELSE me.start_at END
FROM me, nb
WHERE a.user_id = $1 AND a.id IN (me.id, nb.id);
