-- The browser and system a session belongs to ("Firefox, Windows"), so that people recognize their devices in the
-- settings and can end a single one.

-- +goose Up
ALTER TABLE sessions ADD COLUMN device text NOT NULL DEFAULT '' CHECK (length(device) <= 60);

-- +goose Down
ALTER TABLE sessions DROP COLUMN device;
