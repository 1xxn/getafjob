-- Company websites to check for a careers page (ADR 0038, #680), from public lists (the domains with JobPosting
-- markup in Web Data Commons), and the release of each list read last.

-- +goose Up
CREATE TABLE career_sites (
  domain        text PRIMARY KEY CHECK (length(domain) BETWEEN 1 AND 253),
  company       text NOT NULL DEFAULT '' CHECK (length(company) <= 300),
  list          text NOT NULL CHECK (length(list) BETWEEN 1 AND 50),
  added_at      timestamptz NOT NULL,
  result        text CHECK (result IN ('found', 'none', 'error')),
  checked_at    timestamptz,
  next_check_at timestamptz
);
CREATE INDEX career_sites_due ON career_sites (next_check_at NULLS FIRST, added_at, domain);

CREATE TABLE site_lists (
  list    text PRIMARY KEY CHECK (length(list) BETWEEN 1 AND 50),
  release text NOT NULL CHECK (length(release) BETWEEN 1 AND 50),
  read_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE site_lists;
DROP TABLE career_sites;
