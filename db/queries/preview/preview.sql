-- name: AddPreview :execrows
-- Nothing is added while limit previews are kept: the room for visitors is bounded.
INSERT INTO previews (id, state, file, expires_at)
SELECT $1, $2, $3, $4 WHERE (SELECT count(*) FROM previews p WHERE p.expires_at > sqlc.arg(now)::timestamptz) < sqlc.arg(max_rows)::bigint;

-- name: PreviewState :one
SELECT state FROM previews WHERE id = $1 AND expires_at > sqlc.arg(now);

-- name: SetPreviewState :execrows
UPDATE previews SET state = $2 WHERE id = $1 AND expires_at > sqlc.arg(now);

-- name: PreviewFile :one
SELECT state, file, expires_at FROM previews WHERE id = $1 AND expires_at > sqlc.arg(now);

-- name: DeletePreview :exec
DELETE FROM previews WHERE id = $1;

-- name: DeleteOldPreviews :execrows
DELETE FROM previews WHERE expires_at <= $1;

-- name: OpenTitles :many
SELECT id, title FROM jobs WHERE status = 'open' ORDER BY id DESC;

-- name: CountOpenJobs :one
SELECT count(*) FROM jobs WHERE status = 'open';

-- name: JobsByID :many
SELECT id, company, title, location, workplace, description,
  coalesce(salary_min, 0)::integer AS salary_min,
  coalesce(salary_max, 0)::integer AS salary_max,
  salary_currency, posted, first_seen FROM jobs
WHERE status = 'open' AND id = ANY (sqlc.arg(ids)::bigint[]);
