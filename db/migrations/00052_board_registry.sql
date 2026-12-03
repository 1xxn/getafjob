-- Board registry (ADR 0038, #676): whether a board lists IT jobs, when it is read again and how often it failed in
-- a row. Boards found in public indexes come as "enumerated". Jobs of company sources that are not IT jobs are
-- remembered by fingerprint only, so their pages are not loaded again in every crawl.

-- +goose Up
ALTER TABLE boards
  ADD COLUMN it_state      text NOT NULL DEFAULT 'unknown' CHECK (it_state IN ('unknown', 'it', 'none', 'gone')),
  ADD COLUMN it_jobs       integer NOT NULL DEFAULT 0 CHECK (it_jobs >= 0),
  ADD COLUMN next_check_at timestamptz,
  ADD COLUMN failures      smallint NOT NULL DEFAULT 0 CHECK (failures >= 0);
ALTER TABLE boards DROP CONSTRAINT boards_origin_check;
ALTER TABLE boards ADD CONSTRAINT boards_origin_check CHECK (origin IN ('admin', 'discovered', 'enumerated'));
CREATE INDEX boards_due ON boards (ats, next_check_at NULLS FIRST, id) WHERE enabled AND it_state <> 'it';

CREATE TABLE skipped_postings (
  fingerprint text PRIMARY KEY CHECK (length(fingerprint) BETWEEN 1 AND 100),
  seen_at     timestamptz NOT NULL
);
CREATE INDEX skipped_postings_seen_at ON skipped_postings (seen_at);

-- +goose Down
DROP TABLE skipped_postings;
DROP INDEX boards_due;
DELETE FROM boards WHERE origin = 'enumerated';
ALTER TABLE boards DROP CONSTRAINT boards_origin_check;
ALTER TABLE boards ADD CONSTRAINT boards_origin_check CHECK (origin IN ('admin', 'discovered'));
ALTER TABLE boards DROP COLUMN failures, DROP COLUMN next_check_at, DROP COLUMN it_jobs, DROP COLUMN it_state;
