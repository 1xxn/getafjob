-- name: UnreadForms :many
-- System role: the jobs that running agents could choose and whose form is not known or due again, the best fit first.
-- What a run saw of a form stays; a wall it met is looked at again when it is due.
SELECT j.id, j.source, j.external_id, j.company, j.title, j.location, j.url, j.apply_url, max(a.score)::smallint AS score
FROM agent_jobs a
JOIN users u ON u.id = a.user_id
JOIN autonomy_settings s ON s.user_id = a.user_id
JOIN jobs j ON j.id = a.job_id
LEFT JOIN job_forms f ON f.job_id = j.id
WHERE u.disabled_at IS NULL AND s.level IN ('approve', 'autonomous') AND (s.paused_at IS NULL OR s.paused_until <= sqlc.arg(now)::timestamptz)
  AND a.score >= a.min_score
  AND NOT EXISTS (SELECT 1 FROM unnest(sqlc.arg(portals)::text[]) p WHERE a.host = p OR a.host LIKE '%.' || p)
  AND (f.job_id IS NULL OR f.next_read <= sqlc.arg(now)::timestamptz AND NOT (f.seen AND f.state = 'read')
    OR NOT f.seen AND f.content_hash <> j.content_hash)
GROUP BY j.id
ORDER BY max(a.score) DESC, j.first_seen DESC, j.id
LIMIT sqlc.arg(max_rows);

-- name: GetForm :one
SELECT job_id, state, fields, hash, seen, read_at FROM job_forms WHERE job_id = $1;

-- name: GetJob :one
SELECT id, source, external_id, company, title, location, url, apply_url, description FROM jobs WHERE id = $1;

-- name: SaveForm :execrows
INSERT INTO job_forms (job_id, state, fields, hash, seen, content_hash, read_at, next_read)
SELECT j.id, sqlc.arg(state)::text, sqlc.arg(fields)::jsonb, sqlc.arg(hash)::text, sqlc.arg(seen)::boolean, j.content_hash,
  sqlc.arg(read_at)::timestamptz, sqlc.arg(next_read)::timestamptz
FROM jobs j WHERE j.id = sqlc.arg(job_id)
ON CONFLICT (job_id) DO UPDATE SET state = EXCLUDED.state, fields = EXCLUDED.fields, hash = EXCLUDED.hash, seen = EXCLUDED.seen,
  content_hash = EXCLUDED.content_hash, read_at = EXCLUDED.read_at, next_read = EXCLUDED.next_read;

-- name: UncheckedForms :many
-- The user's jobs with a known form that was not checked yet, or on another basis, or that changed since.
SELECT j.id, j.source, j.external_id, j.company, j.title, j.location, j.url, j.apply_url, j.description, a.score, f.fields, f.hash
FROM agent_jobs a
JOIN jobs j ON j.id = a.job_id
JOIN job_forms f ON f.job_id = a.job_id AND f.state = 'read'
LEFT JOIN form_checks c ON c.user_id = a.user_id AND c.job_id = a.job_id
WHERE a.user_id = sqlc.arg(user_id) AND a.score >= a.min_score
  AND (c.job_id IS NULL OR c.basis <> sqlc.arg(basis)::text OR c.form_hash <> f.hash)
ORDER BY a.score DESC, a.first_seen DESC, a.job_id
LIMIT sqlc.arg(max_rows);

-- name: SaveChecks :exec
INSERT INTO form_checks (user_id, job_id, form_hash, basis, misfit, open_count, open, checked_at)
SELECT sqlc.arg(user_id)::uuid, r.job_id, r.form_hash, sqlc.arg(basis)::text, r.misfit, jsonb_array_length(r.open), r.open, sqlc.arg(at)::timestamptz
FROM jsonb_to_recordset(sqlc.arg(checks)::jsonb) AS r (job_id bigint, form_hash text, misfit text, open jsonb)
JOIN jobs j ON j.id = r.job_id
ON CONFLICT (user_id, job_id) DO UPDATE SET form_hash = EXCLUDED.form_hash, basis = EXCLUDED.basis, misfit = EXCLUDED.misfit,
  open_count = EXCLUDED.open_count, open = EXCLUDED.open, checked_at = EXCLUDED.checked_at;

-- name: CountStandings :many
-- How the jobs of the user stand; strong counts those with at least that score.
SELECT a.standing, count(*)::integer AS jobs, count(*) FILTER (WHERE a.score >= sqlc.arg(strong_score)::smallint)::integer AS strong
FROM agent_jobs a
WHERE a.user_id = sqlc.arg(user_id) AND NOT a.planned AND a.score >= a.min_score
  AND NOT EXISTS (SELECT 1 FROM unnest(sqlc.arg(portals)::text[]) p WHERE a.host = p OR a.host LIKE '%.' || p)
GROUP BY a.standing;

-- name: Undecided :one
-- Whether no job of the user is ready although forms of theirs were never looked at.
SELECT coalesce(bool_or(a.form_state = '') AND NOT bool_or(a.standing = 'ready'), false)::boolean
FROM agent_jobs a
WHERE a.user_id = sqlc.arg(user_id) AND NOT a.planned AND a.score >= a.min_score
  AND NOT EXISTS (SELECT 1 FROM unnest(sqlc.arg(portals)::text[]) p WHERE a.host = p OR a.host LIKE '%.' || p);

-- name: Candidates :many
SELECT a.job_id, j.title, j.company, j.location, j.url, a.score, a.standing, a.misfit, a.open_count, a.first_seen
FROM agent_jobs a JOIN jobs j ON j.id = a.job_id
WHERE a.user_id = sqlc.arg(user_id) AND NOT a.planned AND a.score >= greatest(a.min_score, sqlc.arg(min_score)::smallint) AND a.standing = ANY (sqlc.arg(standings)::text[])
  AND NOT EXISTS (SELECT 1 FROM unnest(sqlc.arg(portals)::text[]) p WHERE a.host = p OR a.host LIKE '%.' || p)
ORDER BY a.score DESC, a.first_seen DESC, a.job_id
LIMIT sqlc.arg(max_rows);

-- name: OpenQuestions :many
SELECT a.job_id, j.company, a.score, c.open
FROM agent_jobs a JOIN jobs j ON j.id = a.job_id JOIN form_checks c ON c.user_id = a.user_id AND c.job_id = a.job_id
WHERE a.user_id = $1 AND NOT a.planned AND a.score >= a.min_score AND a.standing = 'waiting'
ORDER BY a.score DESC, a.first_seen DESC, a.job_id
LIMIT 300;

-- name: LackingSkills :many
-- The technologies that open jobs with one of the user's titles ask for and the profile does not name, as the match found
-- them.
SELECT s.name::text AS name, count(*)::integer AS jobs
FROM matches m
JOIN jobs j ON j.id = m.job_id
CROSS JOIN LATERAL jsonb_array_elements(m.reasons) r
CROSS JOIN LATERAL unnest(string_to_array(concat_ws(', ', nullif(r.value->'params'->>'missing', ''), nullif(r.value->'params'->>'more', '')), ', ')) s (name)
WHERE m.user_id = $1 AND j.status = 'open' AND m.decision <> 'skip' AND r.value->>'code' IN ('skills.fit', 'skills.none')
  AND (m.reasons @> '[{"code": "title.exact"}]' OR m.reasons @> '[{"code": "title.synonym"}]')
GROUP BY s.name
ORDER BY count(*) DESC, s.name
LIMIT 100;

-- name: PlannedApplications :many
-- What the agent starts next on its own; what the user chose is not planned, they started it.
SELECT a.id, a.job_id, a.start_at, j.title, j.company, j.location, j.url, j.first_seen, coalesce(m.score, 0)::smallint AS score,
  coalesce(m.reasons, '[]')::jsonb AS reasons, coalesce(c.open_count, 0)::smallint AS open_count,
  coalesce(f.state = 'read' AND c.form_hash = f.hash, false)::boolean AS checked
FROM applications a
JOIN jobs j ON j.id = a.job_id
LEFT JOIN matches m ON m.user_id = a.user_id AND m.job_id = a.job_id
LEFT JOIN job_forms f ON f.job_id = a.job_id
LEFT JOIN form_checks c ON c.user_id = a.user_id AND c.job_id = a.job_id
WHERE a.user_id = $1 AND a.state = 'queued' AND a.wanted_at IS NULL AND NOT a.urgent
ORDER BY a.start_at NULLS FIRST, a.queue_pos, a.id;

-- name: ClaimQuestion :execrows
INSERT INTO foresight_users (user_id, asked_at) VALUES (sqlc.arg(user_id), sqlc.arg(at)::timestamptz)
ON CONFLICT (user_id) DO UPDATE SET asked_at = EXCLUDED.asked_at
WHERE foresight_users.asked_at IS NULL OR foresight_users.asked_at <= sqlc.arg(since)::timestamptz;

-- name: Dismissed :one
SELECT sealed FROM foresight_users WHERE user_id = $1;

-- name: SaveDismissed :exec
INSERT INTO foresight_users (user_id, sealed) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET sealed = EXCLUDED.sealed;
