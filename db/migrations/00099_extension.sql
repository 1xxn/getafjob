-- The browser extension is a device too: it sends from the user's own browser, but only to the systems it knows.

-- +goose Up
ALTER TABLE devices ADD COLUMN kind text NOT NULL DEFAULT 'program' CHECK (kind IN ('program', 'extension'));
ALTER TABLE devices DROP CONSTRAINT devices_system_check;
ALTER TABLE devices ADD CONSTRAINT devices_system_check CHECK (system IN ('windows', 'macos', 'linux', 'chromeos'));

-- +goose Down
DELETE FROM devices WHERE kind = 'extension' OR system = 'chromeos';
ALTER TABLE devices DROP CONSTRAINT devices_system_check;
ALTER TABLE devices ADD CONSTRAINT devices_system_check CHECK (system IN ('windows', 'macos', 'linux'));
ALTER TABLE devices DROP COLUMN kind;
