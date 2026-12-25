-- When a planned application starts: the first ones of a user with notice, later ones spread over the day. Empty: at once.
-- foresight_users remembers when a question was last pushed to the user, and sealed with their key what they do not want
-- to be asked again.

-- +goose Up
ALTER TABLE applications ADD COLUMN start_at timestamptz;

CREATE TABLE foresight_users (
  user_id  uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  asked_at timestamptz,
  sealed   bytea CHECK (length(sealed) <= 65536)
);
ALTER TABLE foresight_users ENABLE ROW LEVEL SECURITY;
ALTER TABLE foresight_users FORCE ROW LEVEL SECURITY;
CREATE POLICY foresight_users_tenant ON foresight_users
  USING (user_id = app_user_id() OR app_is_system())
  WITH CHECK (user_id = app_user_id() OR app_is_system());

-- +goose Down
DROP TABLE foresight_users;
ALTER TABLE applications DROP COLUMN start_at;
