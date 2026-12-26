-- name: AddConversation :one
INSERT INTO support_conversations (id, user_id, visitor, locale, topic, application_id, state, opened_at, last_at, waiting_since,
  customer_read_at, operator_read_at, address_hash, network_hash)
VALUES (sqlc.arg(id), sqlc.narg(user_id), sqlc.narg(visitor), sqlc.arg(locale), sqlc.arg(topic),
  (SELECT a.id FROM applications a WHERE a.id = sqlc.narg(application_id) AND a.user_id = sqlc.narg(user_id)),
  sqlc.arg(state), sqlc.arg(at), sqlc.arg(at), sqlc.narg(waiting_since), sqlc.arg(at), 'epoch', sqlc.narg(address_hash), sqlc.narg(network_hash))
RETURNING *;

-- name: Conversation :one
SELECT * FROM support_conversations WHERE id = $1;

-- name: OwnConversation :one
SELECT * FROM support_conversations WHERE id = sqlc.arg(id) AND user_id IS NOT DISTINCT FROM sqlc.narg(user_id);

-- name: UserConversations :many
SELECT sqlc.embed(c), (SELECT count(*) FROM support_messages m WHERE m.conversation_id = c.id AND m.kind = 'operator' AND m.at > c.customer_read_at) AS unread
FROM support_conversations c WHERE c.user_id = sqlc.arg(user_id)::uuid ORDER BY c.last_at DESC LIMIT sqlc.arg(max_rows);

-- name: UserUnread :one
SELECT count(*) FROM support_messages m JOIN support_conversations c ON c.id = m.conversation_id
WHERE c.user_id = sqlc.arg(user_id)::uuid AND m.kind = 'operator' AND m.at > c.customer_read_at;

-- name: Inbox :many
-- What waits for an answer comes longest waiting first, everything else newest first.
SELECT sqlc.embed(c), coalesce(u.display_name, '')::text AS name, coalesce(u.email, '')::text AS email, coalesce(o.display_name, '')::text AS assignee,
  (SELECT count(*) FROM support_messages m WHERE m.conversation_id = c.id AND m.kind = 'customer' AND m.at > c.operator_read_at) AS unread
FROM support_conversations c LEFT JOIN users u ON u.id = c.user_id LEFT JOIN users o ON o.id = c.assigned_to
WHERE c.state <> 'unconfirmed'
  AND (cardinality(sqlc.arg(states)::text[]) = 0 OR c.state = ANY (sqlc.arg(states)::text[]))
  AND (sqlc.narg(user_id)::uuid IS NULL OR c.user_id = sqlc.narg(user_id))
  AND (sqlc.narg(assigned_to)::uuid IS NULL OR c.assigned_to = sqlc.narg(assigned_to))
  AND (sqlc.arg(topic)::text = '' OR c.topic = sqlc.arg(topic))
  AND (sqlc.arg(query)::text = '' OR c.number::text = sqlc.arg(query) OR u.email ILIKE '%' || sqlc.arg(query) || '%' ESCAPE '\'
    OR u.display_name ILIKE '%' || sqlc.arg(query) || '%' ESCAPE '\' OR c.address_hash = sqlc.narg(address_hash))
ORDER BY (c.waiting_since IS NULL), c.waiting_since, c.last_at DESC, c.id
LIMIT sqlc.arg(max_rows) OFFSET sqlc.arg(skip);

-- name: InboxCounts :many
SELECT state, count(*) AS n FROM support_conversations WHERE state <> 'unconfirmed' GROUP BY state;

-- name: AddMessage :execrows
INSERT INTO support_messages (id, conversation_id, user_id, kind, actor, sealed, at, mail, mail_due, mail_hash)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT DO NOTHING;

-- name: Messages :many
SELECT * FROM support_messages WHERE conversation_id = $1 ORDER BY at, id;

-- name: AddFile :exec
INSERT INTO support_files (id, message_id, conversation_id, user_id, created_at) VALUES ($1, $2, $3, $4, $5);

-- name: FileMessage :one
SELECT f.conversation_id, m.id AS message_id, m.user_id, m.sealed FROM support_files f JOIN support_messages m ON m.id = f.message_id WHERE f.id = $1;

-- name: UserFiles :many
SELECT id FROM support_files WHERE user_id = sqlc.arg(user_id)::uuid;

-- name: ConversationFiles :many
SELECT id FROM support_files WHERE conversation_id = $1;

-- name: CustomerWrote :exec
UPDATE support_conversations SET state = CASE WHEN first_answer_at IS NULL THEN 'new' ELSE 'us' END, last_at = sqlc.arg(at),
  waiting_since = coalesce(waiting_since, sqlc.arg(at)), customer_read_at = sqlc.arg(at), closed_at = NULL
WHERE id = sqlc.arg(id);

-- name: OperatorWrote :exec
UPDATE support_conversations SET state = 'them', last_at = sqlc.arg(at), waiting_since = NULL, told_at = NULL, operator_read_at = sqlc.arg(at), closed_at = NULL,
  first_answer_at = coalesce(first_answer_at, sqlc.arg(at)), assigned_to = coalesce(assigned_to, sqlc.arg(actor))
WHERE id = sqlc.arg(id);

-- name: CloseConversation :execrows
UPDATE support_conversations SET state = 'done', closed_at = sqlc.arg(at), waiting_since = NULL, told_at = NULL WHERE id = sqlc.arg(id) AND state <> 'done';

-- name: SetHelpful :exec
UPDATE support_conversations SET helpful = $2 WHERE id = $1;

-- name: AssignConversation :execrows
UPDATE support_conversations SET assigned_to = $2 WHERE id = $1;

-- name: CustomerRead :execrows
UPDATE support_conversations c SET customer_read_at = sqlc.arg(at) WHERE c.id = sqlc.arg(id) AND c.user_id IS NOT DISTINCT FROM sqlc.narg(user_id)
  AND EXISTS (SELECT 1 FROM support_messages m WHERE m.conversation_id = c.id AND m.kind = 'operator' AND m.at > c.customer_read_at);

-- name: OperatorRead :execrows
UPDATE support_conversations c SET operator_read_at = sqlc.arg(at) WHERE c.id = sqlc.arg(id)
  AND EXISTS (SELECT 1 FROM support_messages m WHERE m.conversation_id = c.id AND m.kind = 'customer' AND m.at > c.operator_read_at);

-- name: ConfirmVisitor :execrows
UPDATE support_conversations SET state = 'new', opened_at = sqlc.arg(at), last_at = sqlc.arg(at), waiting_since = sqlc.arg(at)
WHERE id = sqlc.arg(id) AND state = 'unconfirmed';

-- name: ConversationsSince :one
SELECT count(*) FILTER (WHERE user_id = sqlc.narg(user_id)) AS by_user, count(*) FILTER (WHERE address_hash = sqlc.narg(address_hash)) AS by_address,
  count(*) FILTER (WHERE network_hash = sqlc.narg(network_hash)) AS by_network, count(*) FILTER (WHERE state = 'unconfirmed') AS unconfirmed
FROM support_conversations WHERE opened_at > sqlc.arg(since);

-- name: MessagesSince :one
SELECT count(*) FROM support_messages WHERE conversation_id = $1 AND kind = 'customer' AND at > $2;

-- name: AllowLook :execrows
INSERT INTO support_looks (application_id, user_id, granted_at, until)
SELECT a.id, a.user_id, sqlc.arg(at), sqlc.arg(until) FROM applications a WHERE a.id = sqlc.arg(application_id) AND a.user_id = sqlc.arg(user_id)
ON CONFLICT (application_id) DO UPDATE SET granted_at = excluded.granted_at, until = excluded.until;

-- name: EndLook :execrows
DELETE FROM support_looks WHERE application_id = $1 AND user_id = $2;

-- name: Look :one
SELECT user_id, until FROM support_looks WHERE application_id = $1 AND until > sqlc.arg(at);

-- name: ApplicationConversations :many
SELECT id FROM support_conversations WHERE application_id = sqlc.arg(application_id)::uuid AND state <> 'done' ORDER BY last_at DESC;

-- name: SetHere :exec
INSERT INTO support_presence (user_id, here, seen_at) VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET here = excluded.here, seen_at = excluded.seen_at;

-- name: Beat :exec
UPDATE support_presence SET seen_at = $2 WHERE user_id = $1;

-- name: Switched :one
SELECT here FROM support_presence WHERE user_id = $1;

-- name: SomebodyHere :one
SELECT EXISTS (SELECT 1 FROM support_presence p JOIN users u ON u.id = p.user_id WHERE p.here AND p.seen_at > sqlc.arg(since) AND u.disabled_at IS NULL AND u.role <> 'user');

-- name: Operators :many
SELECT id FROM users WHERE role <> 'user' AND disabled_at IS NULL ORDER BY created_at;

-- name: PersonName :one
SELECT display_name, email::text AS email, locale FROM users WHERE id = $1;

-- name: FirstAnswers :one
-- How long people waited for the first answer: half of them and three of four at most this many seconds. Without the
-- conversations support began, whose first message is an answer already.
SELECT count(*) AS n, coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM first_answer_at - opened_at)), 0)::float8 AS half,
  coalesce(percentile_cont(0.75) WITHIN GROUP (ORDER BY extract(epoch FROM first_answer_at - opened_at)), 0)::float8 AS most
FROM support_conversations WHERE first_answer_at > opened_at + interval '2 seconds' AND opened_at >= sqlc.arg(since) AND state <> 'unconfirmed';

-- name: Waiting :many
SELECT waiting_since::timestamptz AS since FROM support_conversations WHERE waiting_since IS NOT NULL ORDER BY waiting_since LIMIT 1000;

-- name: Verdicts :one
SELECT count(*) FILTER (WHERE helpful) AS yes, count(*) FILTER (WHERE NOT helpful) AS no FROM support_conversations WHERE last_at >= $1;

-- name: Days :many
SELECT (opened_at AT TIME ZONE sqlc.arg(zone)::text)::date::text AS day, count(*) AS opened, count(first_answer_at) AS answered,
  coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM first_answer_at - opened_at)), 0)::float8 AS half
FROM support_conversations WHERE state <> 'unconfirmed' AND opened_at >= sqlc.arg(since) AND opened_at < sqlc.arg(until) GROUP BY 1 ORDER BY 1;

-- name: DueMails :many
SELECT conversation_id, max(mail_tries)::int AS tries FROM support_messages WHERE mail = 'pending' GROUP BY conversation_id HAVING min(mail_due) <= sqlc.arg(at) ORDER BY min(mail_due) LIMIT 50;

-- name: SetMails :execrows
UPDATE support_messages SET mail = sqlc.arg(state), mail_tries = mail_tries + 1, mail_due = sqlc.narg(due)
WHERE conversation_id = sqlc.arg(id) AND mail = 'pending' AND at <= sqlc.arg(until);

-- name: LastMailFailed :execrows
UPDATE support_messages SET mail = 'failed' WHERE id = (
  SELECT m.id FROM support_messages m WHERE m.conversation_id = $1 AND m.mail = 'sent' ORDER BY m.at DESC LIMIT 1);

-- name: Untold :many
SELECT * FROM support_conversations WHERE waiting_since IS NOT NULL AND told_at IS NULL AND state <> 'unconfirmed' ORDER BY waiting_since LIMIT 50;

-- name: SetTold :exec
UPDATE support_conversations SET told_at = $2 WHERE id = $1;

-- name: Silent :many
SELECT * FROM support_conversations WHERE state = 'them' AND last_at < $1 LIMIT 100;

-- name: Old :many
SELECT id, user_id FROM support_conversations WHERE state = 'done' AND closed_at < sqlc.arg(closed)::timestamptz OR state = 'unconfirmed' AND opened_at < sqlc.arg(unconfirmed)::timestamptz LIMIT 100;

-- name: DeleteConversation :exec
DELETE FROM support_conversations WHERE id = $1;

-- name: ForgetNetworks :exec
UPDATE support_conversations SET network_hash = NULL WHERE network_hash IS NOT NULL AND opened_at < $1;

-- name: Snippets :many
SELECT * FROM support_snippets ORDER BY lower(title), id;

-- name: SaveSnippet :exec
INSERT INTO support_snippets (id, title, text_en, text_de, changed_at) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (id) DO UPDATE SET title = excluded.title, text_en = excluded.text_en, text_de = excluded.text_de, changed_at = excluded.changed_at;

-- name: DeleteSnippet :execrows
DELETE FROM support_snippets WHERE id = $1;

-- name: Tell :exec
SELECT pg_notify(sqlc.arg(channel)::text, sqlc.arg(payload)::text);

-- name: UserWithEmail :one
SELECT id FROM users WHERE email = sqlc.arg(email)::text::citext AND disabled_at IS NULL;
