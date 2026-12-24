-- When the user allowed the language model to answer form questions from their profile; NULL: nothing of theirs goes
-- to it, also where the instance has a key.

-- +goose Up
ALTER TABLE autonomy_settings ADD COLUMN assist_at timestamptz;

-- +goose Down
ALTER TABLE autonomy_settings DROP COLUMN assist_at;
