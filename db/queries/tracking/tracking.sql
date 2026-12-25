-- name: GetMailbox :one
SELECT * FROM tracking_mailboxes WHERE user_id = $1;

-- name: SaveMailbox :exec
INSERT INTO tracking_mailboxes (user_id, host, port, tls, username, encrypted_password, enabled, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
ON CONFLICT (user_id) DO UPDATE SET
  host = EXCLUDED.host,
  port = EXCLUDED.port,
  tls = EXCLUDED.tls,
  username = EXCLUDED.username,
  encrypted_password = EXCLUDED.encrypted_password,
  enabled = EXCLUDED.enabled,
  updated_at = EXCLUDED.updated_at;

-- name: UpdateMailboxCursor :exec
UPDATE tracking_mailboxes SET
  last_uid = $2,
  uid_validity = $3,
  last_checked_at = $4,
  last_error = $5,
  updated_at = $4
WHERE user_id = $1;

-- name: EnabledMailboxes :many
-- System role: the mailboxes to check; with a run, only those of users a form may be waiting for a code of.
SELECT m.user_id FROM tracking_mailboxes m
WHERE m.enabled AND (sqlc.narg(waiting_since)::timestamptz IS NULL OR EXISTS (
  SELECT FROM applications a WHERE a.user_id = m.user_id AND a.state = 'needs_input' AND a.updated_at > sqlc.narg(waiting_since)::timestamptz))
ORDER BY coalesce(m.last_checked_at, to_timestamp(0));

-- name: Address :one
SELECT * FROM mail_addresses WHERE user_id = $1;

-- name: UseAddress :execrows
-- System role: takes an address for good.
INSERT INTO mail_address_hashes (hash) VALUES ($1) ON CONFLICT DO NOTHING;

-- name: CreateAddress :execrows
INSERT INTO mail_addresses (user_id, local_part, created_at) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: SetAddress :execrows
UPDATE mail_addresses SET in_forms = $2, auto_follow_up = $3 WHERE user_id = $1;

-- name: AddressOwner :one
-- System role: whose address it is.
SELECT user_id FROM mail_addresses WHERE local_part = $1;

-- name: FollowUpUsers :many
-- System role: users who let the follow-up go out by itself.
SELECT user_id FROM mail_addresses WHERE auto_follow_up;

-- name: Applications :many
-- The applications a mail can belong to.
SELECT a.id, a.state, j.company, j.title, coalesce(nullif(j.apply_url, ''), j.url) AS url, a.created_at, a.updated_at
FROM applications a
JOIN jobs j ON j.id = a.job_id
WHERE a.user_id = $1 AND a.state NOT IN ('discovered', 'matched', 'queued', 'skipped')
ORDER BY a.updated_at DESC LIMIT 1000;

-- name: AddMessage :execrows
INSERT INTO mail_messages (id, user_id, application_id, candidates, outgoing, via, folder, kind, unsure, slots, deadline,
  agreed_at, state, previous_state, hash, sealed, has_file, is_read, code_waits, delivery, at, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22)
ON CONFLICT DO NOTHING;

-- name: UpdateMessage :execrows
UPDATE mail_messages SET application_id = $3, candidates = $4, folder = $5, kind = $6, unsure = $7, slots = $8, deadline = $9,
  agreed_at = $10, state = $11, previous_state = $12, hash = $13, sealed = $14, has_file = $15, is_read = $16, code_waits = $17,
  delivery = $18, at = $19, outgoing = $20
WHERE id = $1 AND user_id = $2;

-- name: DeleteMessage :exec
DELETE FROM mail_messages WHERE id = $1 AND user_id = $2;

-- name: Message :one
SELECT * FROM mail_messages WHERE id = $1 AND user_id = $2;

-- name: MessageOwner :one
-- System role: whose mail a reply address belongs to.
SELECT user_id FROM mail_messages WHERE id = $1;

-- name: Thread :many
SELECT * FROM mail_messages WHERE user_id = $1 AND application_id = $2 AND is_read AND folder = 'inbox' ORDER BY at, created_at;

-- name: Messages :many
SELECT * FROM mail_messages WHERE user_id = $1 AND is_read ORDER BY at DESC, created_at DESC LIMIT sqlc.arg(lim);

-- name: OpenMessages :many
-- The mails that wait for a word of the user: which application they belong to, or whether they mean what they seem to.
SELECT * FROM mail_messages WHERE user_id = $1 AND is_read AND NOT outgoing AND folder = 'inbox'
  AND (application_id IS NULL AND kind NOT IN ('other', 'code') OR application_id IS NOT NULL AND unsure)
ORDER BY at DESC, created_at DESC LIMIT sqlc.arg(lim);

-- name: CountOpenMessages :one
-- How many OpenMessages finds; the pages show the number on every load.
SELECT count(*) FROM mail_messages WHERE user_id = $1 AND is_read AND NOT outgoing AND folder = 'inbox'
  AND (application_id IS NULL AND kind NOT IN ('other', 'code') OR application_id IS NOT NULL AND unsure);

-- name: ByHash :one
SELECT * FROM mail_messages WHERE user_id = $1 AND hash = ANY(sqlc.arg(hashes)::bytea[]) AND application_id IS NOT NULL
ORDER BY at DESC LIMIT 1;

-- name: KnownHash :one
SELECT EXISTS (SELECT FROM mail_messages WHERE user_id = $1 AND hash = $2 AND id <> $3);

-- name: WaitingCodes :many
-- System role: codes and links a form may still wait for.
SELECT user_id, id, at FROM mail_messages WHERE code_waits ORDER BY at LIMIT 500;

-- name: Undone :many
-- System role: mails that were stored but not read or not sent on, for a second try.
SELECT user_id, id, is_read FROM mail_messages WHERE (delivery = 'pending' OR NOT is_read) AND created_at < $1 ORDER BY created_at LIMIT 500;

-- name: OldFiles :many
-- System role: originals past their time.
SELECT user_id, id FROM mail_messages WHERE has_file AND created_at < $1 AND delivery <> 'pending' ORDER BY created_at LIMIT 500;

-- name: CountSent :one
SELECT count(*)::bigint FROM mail_messages WHERE user_id = $1 AND outgoing AND created_at > $2;

-- name: UserFiles :many
SELECT id FROM mail_messages WHERE user_id = $1 AND has_file;

-- name: SilentApplications :many
-- Applications sent before a day without a word since, not from the company and not from the user, and no follow-up yet.
SELECT a.id FROM applications a
WHERE a.user_id = $1 AND a.state IN ('submitted', 'confirmed') AND a.updated_at < sqlc.arg(before)::timestamptz
  AND NOT EXISTS (SELECT FROM mail_messages m WHERE m.application_id = a.id AND m.at >= sqlc.arg(before)::timestamptz)
  AND NOT EXISTS (SELECT FROM mail_messages m WHERE m.application_id = a.id AND m.outgoing AND m.kind = 'follow_up')
  AND EXISTS (SELECT FROM mail_messages m WHERE m.application_id = a.id AND NOT m.outgoing)
ORDER BY a.updated_at LIMIT 50;
