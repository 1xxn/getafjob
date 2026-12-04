-- Detection lag per source (ADR 0039, #718): when the source says a job went online (where it gives a time) and which
-- source found it first, so Admin > Sources can show how long after publication getafjob saw new jobs.

-- +goose Up
ALTER TABLE jobs
  ADD COLUMN posted_at timestamptz,
  ADD COLUMN found_by  text;

-- +goose Down
ALTER TABLE jobs DROP COLUMN found_by, DROP COLUMN posted_at;
