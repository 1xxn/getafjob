-- name: Options :one
SELECT tailor_cv, letters FROM document_options WHERE user_id = $1;

-- name: SetOptions :exec
INSERT INTO document_options (user_id, tailor_cv, letters) VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET tailor_cv = excluded.tailor_cv, letters = excluded.letters;

-- name: Edits :many
SELECT job_id, sealed FROM letter_edits WHERE user_id = $1;

-- name: SaveEdit :exec
INSERT INTO letter_edits (user_id, job_id, sealed, updated_at) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, job_id) DO UPDATE SET sealed = excluded.sealed, updated_at = excluded.updated_at;

-- name: DeleteEdit :exec
DELETE FROM letter_edits WHERE user_id = $1 AND job_id = $2;

-- name: KeepSent :exec
INSERT INTO sent_documents (application_id, user_id, sealed, updated_at)
SELECT a.id, a.user_id, @sealed, @updated_at FROM applications a WHERE a.id = @application_id AND a.user_id = @user_id
ON CONFLICT (application_id) DO UPDATE SET sealed = excluded.sealed, updated_at = excluded.updated_at;

-- name: Sent :one
SELECT sealed, updated_at FROM sent_documents WHERE user_id = $1 AND application_id = $2;
