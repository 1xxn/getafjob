-- The watch pass (ADR 0039, #714): a frequent pass between full crawls that looks for new postings only. Its runs are
-- marked, so crawl status and schedule still follow the full crawls; boards remember when a pass read them last and
-- when they last had a new job, so busy boards are read first.

-- +goose Up
ALTER TABLE crawl_runs ADD COLUMN watch boolean NOT NULL DEFAULT false;
ALTER TABLE boards
  ADD COLUMN watched_at timestamptz,
  ADD COLUMN new_at     timestamptz;
CREATE INDEX boards_watch ON boards (watched_at NULLS FIRST, id) WHERE enabled AND it_state = 'it';

-- +goose Down
DROP INDEX boards_watch;
ALTER TABLE boards DROP COLUMN new_at, DROP COLUMN watched_at;
ALTER TABLE crawl_runs DROP COLUMN watch;
