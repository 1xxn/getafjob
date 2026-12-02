-- The minimum fit for applications that start on their own defaults to 60, where a job counts as a good fit
-- (#618): at 80 the scores of real postings rarely reach it, so "prepare" and "send on their own" did nothing.
-- Stored settings keep their value; the automation settings show how many open jobs reach it.

-- +goose Up
ALTER TABLE autonomy_settings ALTER COLUMN min_score SET DEFAULT 60;

-- +goose Down
ALTER TABLE autonomy_settings ALTER COLUMN min_score SET DEFAULT 80;
