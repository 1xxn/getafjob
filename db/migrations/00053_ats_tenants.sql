-- Job systems in the Common Crawl URL index (ADR 0038, #677): how many tenants each lists, from the last index
-- read. Systems without an adapter show which one to build next; boards of the others join the registry.

-- +goose Up
CREATE TABLE ats_tenants (
  system     text PRIMARY KEY CHECK (length(system) BETWEEN 1 AND 50),
  supported  boolean NOT NULL,
  tenants    integer NOT NULL CHECK (tenants >= 0),
  crawl      text NOT NULL CHECK (length(crawl) BETWEEN 1 AND 50),
  counted_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE ats_tenants;
