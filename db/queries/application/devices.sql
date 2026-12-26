-- The programs on the users' own computers (internal/application/devices.go).

-- name: SaveDeviceCode :exec
INSERT INTO device_codes (user_id, code_hash, expires_at) VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET code_hash = EXCLUDED.code_hash, expires_at = EXCLUDED.expires_at;

-- name: TakeDeviceCode :one
-- System role: a code opens once, and only for an account that may send.
DELETE FROM device_codes WHERE code_hash = $1 AND expires_at > sqlc.arg(now)::timestamptz AND may_send(user_id) RETURNING user_id;

-- name: AddDevice :one
-- System role. Nothing when the user has as many as allowed.
INSERT INTO devices (user_id, name, system, version, kind, token_hash, created_at, seen_at)
SELECT sqlc.arg(user_id)::uuid, sqlc.arg(name)::text, sqlc.arg(system)::text, sqlc.arg(version)::text, sqlc.arg(kind)::text, sqlc.arg(token_hash)::bytea,
  sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz
WHERE (SELECT count(*) FROM devices d WHERE d.user_id = sqlc.arg(user_id)::uuid) < sqlc.arg(most)::bigint
RETURNING id;

-- name: DeviceByToken :one
-- System role. The key of an account that may not send opens nothing.
SELECT id, user_id, name, system, version, created_at, seen_at, paused, kind FROM devices WHERE token_hash = $1 AND may_send(user_id);

-- name: SeeDevice :exec
UPDATE devices SET seen_at = $3, paused = $4, version = $5 WHERE id = $1 AND user_id = $2;

-- name: Devices :many
SELECT id, user_id, name, system, version, created_at, seen_at, paused, kind FROM devices WHERE user_id = $1 ORDER BY created_at;

-- name: RemoveDevice :execrows
DELETE FROM devices WHERE id = $1 AND user_id = $2;

-- name: LastOfDevice :one
-- The application a device worked on last.
SELECT j.title, j.company, a.state, r.leased_at, r.finished_at FROM runs r
JOIN applications a ON a.id = r.application_id JOIN jobs j ON j.id = a.job_id
WHERE r.device_id = $1 AND r.user_id = $2 ORDER BY r.leased_at DESC LIMIT 1;

-- name: WithoutDevice :many
-- System role: queued applications to systems that take one only from the user's own computer (strict: system or domain ->
-- anything), of users whose computer was not there since away. The extension counts where it can send (LeaseCandidate).
SELECT a.id, a.user_id FROM applications a JOIN jobs j ON j.id = a.job_id
CROSS JOIN LATERAL (SELECT lower(coalesce(substring(coalesce(nullif(j.apply_url, ''), j.url) from '^[a-zA-Z]+://([^/:?#]+)'), '')) AS host OFFSET 0) h
WHERE a.state = 'queued' AND NOT a.queue_paused AND (a.urgent OR a.start_at IS NULL OR a.start_at <= sqlc.arg(now)::timestamptz)
  AND coalesce(sqlc.arg(strict)::jsonb->substring(h.host from '[^.]+\.[^.]+$'), sqlc.arg(strict)::jsonb->lower(split_part(j.source, ':', 1))) IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM devices d WHERE d.user_id = a.user_id AND d.seen_at > sqlc.arg(away)::timestamptz
    AND (d.kind = 'program' OR coalesce(((sqlc.arg(strict)::jsonb->substring(h.host from '[^.]+\.[^.]+$'))->>'extension' = 'true'
    OR lower(j.source) LIKE 'greenhouse:%' AND coalesce(nullif(j.apply_url, ''), j.url) ~ '[?&]gh_jid=[0-9]+'), false)))
ORDER BY a.id LIMIT 500;

-- name: DeviceOffered :one
SELECT EXISTS (SELECT 1 FROM device_offers o WHERE o.user_id = $1);

-- name: SaveDeviceOffered :exec
INSERT INTO device_offers (user_id, at) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: SentFromServer :one
-- The system the server last sent one of the user's applications to, of those that look at the address.
SELECT r.system FROM runs r WHERE r.user_id = $1 AND NOT r.home AND r.outcome = 'submitted' AND r.leased_at > $2
  AND r.system = ANY (sqlc.arg(systems)::text[]) ORDER BY r.leased_at DESC LIMIT 1;
