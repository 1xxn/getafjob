-- What users told the agent in a sentence, with the state before it, sealed with their key, so that it can be undone.
-- A pause may have an end.

-- +goose Up
CREATE TABLE wishes (
  id        uuid PRIMARY KEY,
  user_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  sealed    bytea NOT NULL,
  said_at   timestamptz NOT NULL,
  undone_at timestamptz
);
CREATE INDEX wishes_user ON wishes (user_id, said_at DESC);
ALTER TABLE wishes ENABLE ROW LEVEL SECURITY;
ALTER TABLE wishes FORCE ROW LEVEL SECURITY;
CREATE POLICY wishes_user ON wishes USING (user_id = app_user_id() OR app_is_system()) WITH CHECK (user_id = app_user_id() OR app_is_system());

ALTER TABLE autonomy_settings ADD COLUMN paused_until timestamptz;

-- +goose Down
ALTER TABLE autonomy_settings DROP COLUMN paused_until;
DROP TABLE wishes;
