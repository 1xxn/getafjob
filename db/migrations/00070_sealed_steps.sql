-- What a run typed into a form is personal: the step's page data is sealed with the user's key. data keeps only what
-- the checks before a submit and the statistics need: which fields are required, empty or wrong, and the sources.

-- +goose Up
ALTER TABLE run_checkpoints ADD COLUMN sealed bytea CHECK (length(sealed) <= 400000);
CREATE INDEX run_checkpoints_unsealed ON run_checkpoints (id) WHERE sealed IS NULL;
CREATE INDEX run_checkpoints_at ON run_checkpoints (at);

-- +goose Down
DROP INDEX run_checkpoints_at;
DROP INDEX run_checkpoints_unsealed;
ALTER TABLE run_checkpoints DROP COLUMN sealed;
