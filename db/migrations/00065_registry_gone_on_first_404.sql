-- A board never read that its system does not know is gone at once (the URL index lags by months): boards that
-- answered 404 or 410 on their first reads become gone and are checked again in a month, like any gone board.

-- +goose Up
UPDATE boards SET it_state = 'gone', it_jobs = 0, next_check_at = now() + interval '30 days'
WHERE it_state = 'unknown' AND last_error IN ('http_404', 'http_410');

-- +goose Down
-- Nothing to undo: a gone board that answers again becomes unknown, none or it on its next read.
SELECT 1;
