-- name: Resolutions :many
SELECT id, method, sealed, created_at FROM answer_resolutions WHERE application_id = $1 AND user_id = $2 ORDER BY id;

-- name: AddResolution :exec
INSERT INTO answer_resolutions (id, user_id, application_id, method, sealed, created_at) VALUES ($1, $2, $3, $4, $5, $6);
