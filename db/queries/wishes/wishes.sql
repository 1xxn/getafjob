-- name: AddWish :exec
INSERT INTO wishes (id, user_id, sealed, said_at) VALUES ($1, $2, $3, $4);

-- name: Wishes :many
SELECT id, sealed, said_at, undone_at FROM wishes WHERE user_id = $1 ORDER BY said_at DESC, id DESC LIMIT $2;

-- name: Wish :one
SELECT id, sealed, said_at, undone_at FROM wishes WHERE user_id = $1 AND id = $2;

-- name: UndoWish :execrows
UPDATE wishes SET undone_at = $3 WHERE user_id = $1 AND id = $2 AND undone_at IS NULL;
