-- Live crawl progress (#755): a running crawl, watch pass or backlog read writes how far it is every few seconds.

-- +goose Up
ALTER TABLE crawl_runs ADD COLUMN progress jsonb;

-- +goose Down
ALTER TABLE crawl_runs DROP COLUMN progress;
