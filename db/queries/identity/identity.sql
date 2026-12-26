-- name: CreateUser :one
INSERT INTO users (email, display_name, role, locale)
VALUES ($1, $2, $3, $4)
RETURNING id, email, display_name, role, locale, disabled_at;

-- name: GetUserByEmail :one
SELECT id, email, display_name, role, locale, disabled_at FROM users WHERE email = $1;

-- name: CreateInvitation :exec
INSERT INTO invitations (email, role, token_hash, created_by, expires_at, cv) VALUES ($1, $2, $3, $4, $5, $6);

-- name: GetInvitationByHash :one
SELECT id, email, role, expires_at, accepted_at, cv FROM invitations WHERE token_hash = $1;

-- name: MarkInvitationAccepted :execrows
UPDATE invitations SET accepted_at = $2, accepted_user = $3 WHERE id = $1 AND accepted_at IS NULL;

-- name: CreateMagicLink :exec
INSERT INTO magic_links (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4);

-- name: CountMagicLinksSince :one
SELECT count(*) FROM magic_links WHERE user_id = $1 AND created_at > $2;

-- name: UseMagicLink :one
UPDATE magic_links SET used_at = $2
WHERE token_hash = $1 AND used_at IS NULL AND expires_at > $2
RETURNING user_id;

-- name: GetUser :one
SELECT id, email, display_name, role, locale, disabled_at FROM users WHERE id = $1;

-- name: CreateSession :exec
INSERT INTO sessions (token_hash, user_id, method, created_at, last_seen_at, expires_at)
VALUES ($1, $2, $3, $4, $4, $5);

-- name: GetSession :one
SELECT s.user_id, s.method, s.created_at, s.last_seen_at, s.expires_at, s.rotated_at, s.replaced_at,
       u.email, u.display_name, u.role, u.locale, u.disabled_at, u.dock_layout
FROM sessions s JOIN users u ON u.id = s.user_id
WHERE s.token_hash = $1;

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = $2 WHERE token_hash = $1;

-- name: DeleteSession :exec
-- Ends the session with all its rotated tokens.
DELETE FROM sessions s USING sessions t
WHERE t.token_hash = $1 AND s.family = t.family;

-- name: DeleteExpired :exec
-- Sessions go at the absolute limit, after idle_since without activity, or as replaced tokens past their grace.
WITH s AS (DELETE FROM sessions WHERE sessions.expires_at < @now OR sessions.last_seen_at < @idle_since
             OR sessions.replaced_at < sqlc.arg(now) - interval '5 minutes'),
     m AS (DELETE FROM magic_links WHERE magic_links.expires_at < @now),
     r AS (DELETE FROM recoveries WHERE recoveries.expires_at < @now),
     e AS (DELETE FROM email_changes WHERE coalesce(email_changes.undo_until, email_changes.expires_at) < @now),
     i AS (DELETE FROM invitations WHERE invitations.expires_at < @now AND invitations.accepted_at IS NULL)
DELETE FROM webauthn_challenges WHERE webauthn_challenges.expires_at < @now;

-- name: InsertAuditEvent :exec
INSERT INTO audit_events (user_id, actor, code, params) VALUES ($1, $2, $3, $4);

-- name: UserAuditEvents :many
SELECT id, actor, code, params, created_at FROM audit_events
WHERE user_id = $1 ORDER BY id ASC;

-- name: ReplaceSession :one
-- Only one request rotates a session; a concurrent one finds it replaced already.
UPDATE sessions SET replaced_at = sqlc.arg(at) WHERE token_hash = sqlc.arg(token_hash) AND replaced_at IS NULL
RETURNING user_id, method, created_at, expires_at, family, device;

-- name: CreateRotatedSession :exec
INSERT INTO sessions (token_hash, user_id, method, created_at, last_seen_at, expires_at, rotated_at, family, device)
VALUES ($1, $2, $3, $4, $5, $6, $5, $7, $8);

-- name: NameSessionDevice :exec
UPDATE sessions SET device = $2 WHERE token_hash = $1;

-- name: DeleteUserSession :execrows
-- One session with all its rotated tokens.
DELETE FROM sessions WHERE user_id = $1 AND family = $2;

-- name: UserSessions :many
-- Only sessions that still work: current token, before the absolute limit, active since idle_since.
SELECT token_hash, method, created_at, last_seen_at, expires_at, family, device FROM sessions
WHERE user_id = @user_id AND replaced_at IS NULL AND expires_at > @now AND last_seen_at > @idle_since
ORDER BY last_seen_at DESC LIMIT 100;

-- name: DeleteOtherSessions :execrows
DELETE FROM sessions o WHERE o.user_id = $1
  AND o.family <> (SELECT k.family FROM sessions k WHERE k.token_hash = sqlc.arg(keep));

-- name: DeleteUserSessions :execrows
DELETE FROM sessions WHERE user_id = $1;

-- name: DeleteUser :execrows
-- The accepted invitation holds the account's e-mail address; it goes with the account (the FK only sets NULL).
WITH i AS (DELETE FROM invitations WHERE invitations.accepted_user = sqlc.arg(user_id))
DELETE FROM users WHERE users.id = sqlc.arg(user_id);

-- name: CreateChallenge :one
INSERT INTO webauthn_challenges (user_id, kind, data, expires_at) VALUES ($1, $2, $3, $4) RETURNING id;

-- name: TakeChallenge :one
-- A challenge is used once.
DELETE FROM webauthn_challenges
WHERE id = $1 AND kind = $2 AND expires_at > sqlc.arg(now)
RETURNING user_id, data;

-- name: UserPasskeys :many
SELECT id, name, credential, created_at, last_used_at FROM passkeys WHERE user_id = $1 ORDER BY created_at;

-- name: InsertPasskey :exec
INSERT INTO passkeys (id, user_id, name, credential, created_at) VALUES ($1, $2, $3, $4, $5);

-- name: UsePasskey :one
UPDATE passkeys SET credential = $3, last_used_at = $4 WHERE id = $1 AND user_id = $2 RETURNING user_id;

-- name: DeletePasskey :execrows
DELETE FROM passkeys WHERE id = $1 AND user_id = $2;

-- name: HasPasskeys :one
SELECT EXISTS (SELECT 1 FROM passkeys WHERE user_id = $1);

-- name: GetRecovery :one
SELECT requested_at, ready_at, expires_at FROM recoveries WHERE user_id = $1;

-- name: StartRecovery :one
-- A pending or ready recovery stays; only an expired one is replaced.
INSERT INTO recoveries (user_id, requested_at, ready_at, expires_at) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id) DO UPDATE
SET requested_at = EXCLUDED.requested_at, ready_at = EXCLUDED.ready_at, expires_at = EXCLUDED.expires_at
WHERE recoveries.expires_at <= EXCLUDED.requested_at
RETURNING ready_at, expires_at;

-- name: UseRecovery :one
DELETE FROM recoveries WHERE user_id = $1 AND ready_at <= sqlc.arg(at) AND expires_at > sqlc.arg(at) RETURNING user_id;

-- name: CancelRecovery :execrows
DELETE FROM recoveries WHERE user_id = $1;

-- name: SetUserLocale :execrows
UPDATE users SET locale = $2 WHERE id = $1;

-- name: PendingInvitations :many
SELECT id, email, role, created_at, expires_at FROM invitations
WHERE accepted_at IS NULL AND expires_at > $1
ORDER BY created_at DESC;

-- name: RevokeInvitation :execrows
DELETE FROM invitations WHERE id = $1 AND accepted_at IS NULL;

-- name: LockAdmins :many
SELECT id FROM users WHERE role = 'owner' AND disabled_at IS NULL FOR UPDATE;

-- name: SetUserRole :execrows
UPDATE users SET role = $2 WHERE id = $1;

-- name: SetUserDisabled :execrows
UPDATE users SET disabled_at = sqlc.narg(disabled_at) WHERE id = sqlc.arg(id);


-- name: SetDockLayout :execrows
UPDATE users SET dock_layout = $2 WHERE id = $1;

-- name: CountSignUps :one
SELECT count(*) FILTER (WHERE email = $1)::bigint AS by_email, count(*) FILTER (WHERE client = $2)::bigint AS by_client
FROM signups WHERE created_at > sqlc.arg(since) AND (email = $1 OR client = $2);

-- name: InsertSignUp :exec
INSERT INTO signups (email, client, created_at) VALUES ($1, $2, $3);

-- name: DeleteOldSignUps :exec
DELETE FROM signups WHERE created_at < $1;

-- name: JoinWaitlist :exec
INSERT INTO waitlist (email, locale, created_at) VALUES ($1, $2, $3) ON CONFLICT (email) DO NOTHING;

-- name: Waitlist :many
SELECT email, locale, created_at, invited_at FROM waitlist ORDER BY created_at, email;

-- name: MarkInvited :exec
UPDATE waitlist SET invited_at = $2 WHERE email = $1;

-- name: UserByIdentity :one
SELECT u.id, u.email, u.display_name, u.role, u.locale, u.disabled_at
FROM user_identities i JOIN users u ON u.id = i.user_id WHERE i.provider = $1 AND i.subject = $2;

-- name: LinkIdentity :exec
INSERT INTO user_identities (provider, subject, user_id, created_at) VALUES ($1, $2, $3, $4)
ON CONFLICT (provider, subject) DO NOTHING;

-- name: UserByMailbox :one
-- The first account of the mailbox behind an address, however the address is written (address_key).
SELECT id, email, display_name, role, locale, disabled_at FROM users
WHERE users.address_key = address_key(sqlc.arg(address)::text) ORDER BY created_at LIMIT 1;

-- name: Leaving :one
-- What stays of a deleted account for 30 days: its mailbox (hashed by the caller), when it began and what it had sent.
SELECT coalesce(u.address_key, '')::text AS mailbox, least(u.created_at, r.since)::timestamptz AS since,
  ((SELECT count(*) FROM submit_attempts t WHERE t.user_id = u.id AND t.outcome = 'submitted' AND t.started_at > sqlc.arg(counted_since))
    + CASE WHEN r.until > sqlc.arg(at) THEN r.sent ELSE 0 END)::integer AS sent
FROM users u LEFT JOIN returned_users r ON r.user_id = u.id WHERE u.id = sqlc.arg(user_id);

-- name: KeepDeleted :exec
INSERT INTO deleted_addresses (hash, since, sent, deleted_at) VALUES ($1, $2, $3, $4)
ON CONFLICT (hash) DO UPDATE SET since = least(deleted_addresses.since, EXCLUDED.since),
  sent = greatest(deleted_addresses.sent, EXCLUDED.sent), deleted_at = EXCLUDED.deleted_at;

-- name: Mailbox :one
SELECT coalesce(address_key, '')::text FROM users WHERE id = $1;

-- name: Returned :exec
-- The account goes on where the deleted one of the same mailbox stopped.
INSERT INTO returned_users (user_id, since, sent, until)
SELECT sqlc.arg(user_id), d.since, d.sent, d.deleted_at + interval '30 days' FROM deleted_addresses d
WHERE d.hash = sqlc.arg(hash) AND d.deleted_at > sqlc.arg(kept_since)::timestamptz;

-- name: DeletePasskeys :execrows
DELETE FROM passkeys WHERE user_id = $1;

-- name: CountAuditEvents :one
SELECT count(*) FROM audit_events WHERE user_id = $1 AND code = $2 AND created_at > $3;

-- name: AddEmailChange :exec
-- Only the latest request waits.
WITH d AS (DELETE FROM email_changes c WHERE c.user_id = sqlc.arg(user_id) AND c.confirmed_at IS NULL)
INSERT INTO email_changes (user_id, new_email, token_hash, created_at, expires_at)
VALUES (sqlc.arg(user_id), sqlc.arg(new_email), sqlc.arg(token_hash), sqlc.arg(created_at), sqlc.arg(expires_at));

-- name: WaitingEmailChange :one
SELECT * FROM email_changes WHERE user_id = $1 AND confirmed_at IS NULL AND expires_at > $2;

-- name: EmailChangeByToken :one
SELECT * FROM email_changes WHERE token_hash = $1 AND user_id = $2 AND confirmed_at IS NULL AND expires_at > $3 FOR UPDATE;

-- name: EmailChangeByUndo :one
SELECT * FROM email_changes WHERE undo_hash = $1 AND undo_until > $2 FOR UPDATE;

-- name: ConfirmEmailChange :exec
UPDATE email_changes SET confirmed_at = $2, old_email = $3, undo_hash = $4, undo_until = $5 WHERE id = $1;

-- name: SetEmail :exec
UPDATE users SET email = $2 WHERE id = $1;

-- name: DeleteEmailChangesSince :exec
DELETE FROM email_changes WHERE user_id = $1 AND created_at >= $2;

-- name: DeleteMagicLinks :exec
DELETE FROM magic_links WHERE user_id = $1;

-- name: DeleteRecovery :exec
DELETE FROM recoveries WHERE user_id = $1;

-- name: DeletePasskeysSince :execrows
DELETE FROM passkeys WHERE user_id = $1 AND created_at >= $2;

-- name: DeleteIdentitiesSince :exec
DELETE FROM user_identities WHERE user_id = $1 AND created_at >= $2;

-- name: KeepTerms :exec
INSERT INTO terms_texts (hash, version, locale, body, first_at) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (hash) DO NOTHING;

-- name: AcceptTerms :execrows
INSERT INTO terms_accepted (user_id, version, hash, at) VALUES ($1, $2, $3, $4) ON CONFLICT (user_id, version) DO NOTHING;

-- name: AcceptedTerms :many
SELECT a.version, a.at, coalesce(t.locale, '')::text AS locale, coalesce(t.body, '')::text AS body
FROM terms_accepted a LEFT JOIN terms_texts t ON t.hash = a.hash WHERE a.user_id = $1 ORDER BY a.at DESC;
