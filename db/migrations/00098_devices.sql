-- Programs on the users' own computers that send for them: who connected which one and when it last asked for work, the
-- codes that connect one, and who has seen the offer of the program. They replace the one key per user, which nothing
-- outside the server's network could use.

-- +goose Up
CREATE TABLE devices (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
  system     text NOT NULL CHECK (system IN ('windows', 'macos', 'linux')),
  version    text NOT NULL CHECK (length(version) <= 40),
  token_hash bytea NOT NULL UNIQUE CHECK (length(token_hash) = 32),
  created_at timestamptz NOT NULL,
  seen_at    timestamptz NOT NULL,
  paused     boolean NOT NULL DEFAULT false
);
CREATE INDEX devices_user_idx ON devices (user_id, seen_at);
ALTER TABLE devices ENABLE ROW LEVEL SECURITY;
ALTER TABLE devices FORCE ROW LEVEL SECURITY;
CREATE POLICY devices_own ON devices USING (user_id = app_user_id() OR app_is_system())
  WITH CHECK (user_id = app_user_id() OR app_is_system());

-- One open code per user: a new one replaces it.
CREATE TABLE device_codes (
  user_id    uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  code_hash  bytea NOT NULL UNIQUE CHECK (length(code_hash) = 32),
  expires_at timestamptz NOT NULL
);
ALTER TABLE device_codes ENABLE ROW LEVEL SECURITY;
ALTER TABLE device_codes FORCE ROW LEVEL SECURITY;
CREATE POLICY device_codes_own ON device_codes USING (user_id = app_user_id() OR app_is_system())
  WITH CHECK (user_id = app_user_id() OR app_is_system());

CREATE TABLE device_offers (
  user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  at      timestamptz NOT NULL
);
ALTER TABLE device_offers ENABLE ROW LEVEL SECURITY;
ALTER TABLE device_offers FORCE ROW LEVEL SECURITY;
CREATE POLICY device_offers_own ON device_offers USING (user_id = app_user_id() OR app_is_system())
  WITH CHECK (user_id = app_user_id() OR app_is_system());

-- A run on a user's computer ends with its device: without one its token opens nothing.
ALTER TABLE runs ADD COLUMN device_id uuid REFERENCES devices (id) ON DELETE SET NULL;
CREATE INDEX runs_device_idx ON runs (device_id) WHERE device_id IS NOT NULL;
ALTER TABLE autonomy_settings DROP COLUMN home_runner_token_hash;

-- +goose Down
ALTER TABLE autonomy_settings ADD COLUMN home_runner_token_hash bytea UNIQUE
  CHECK (home_runner_token_hash IS NULL OR length(home_runner_token_hash) = 32);
ALTER TABLE runs DROP COLUMN device_id;
DROP TABLE device_offers;
DROP TABLE device_codes;
DROP TABLE devices;
