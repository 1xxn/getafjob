-- Coverage (ADR 0038, #674): jobs the user found elsewhere and added by their link, with whether getafjob knew them
-- and which channel should have found them. No user column: coverage is a fact about the sources.

-- +goose Up
CREATE TABLE coverage_reports (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  url         text NOT NULL CHECK (length(url) BETWEEN 1 AND 2000),
  host        text NOT NULL CHECK (length(host) <= 255),
  channel     text NOT NULL CHECK (channel IN ('portal', 'ats', 'ats_other', 'public', 'careers')),
  outcome     text NOT NULL CHECK (outcome IN ('known', 'hidden', 'new', 'unreadable')),
  job_id      bigint REFERENCES jobs (id) ON DELETE SET NULL,
  reported_at timestamptz NOT NULL
);
CREATE INDEX coverage_reports_reported_at ON coverage_reports (reported_at);

-- +goose Down
DROP TABLE coverage_reports;
