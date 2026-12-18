-- What a source keeps between reads of a board (#802): the searches a Workday board's facets gave, so later reads
-- skip its unfiltered first page. NULL until the first read that keeps something.

-- +goose Up
ALTER TABLE boards ADD COLUMN memo jsonb;

-- +goose Down
ALTER TABLE boards DROP COLUMN memo;
