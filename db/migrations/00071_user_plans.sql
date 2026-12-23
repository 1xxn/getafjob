-- How many applications a user may send in 30 days when the instance limits them. Without a row the instance's own
-- number applies; 0 means no limit. Until: the plan ends then and the instance's number applies again.

-- +goose Up
CREATE TABLE user_plans (
  user_id    uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  per_month  integer NOT NULL CHECK (per_month BETWEEN 0 AND 100000),
  until      timestamptz,
  updated_at timestamptz NOT NULL
);
ALTER TABLE user_plans ENABLE ROW LEVEL SECURITY;
ALTER TABLE user_plans FORCE ROW LEVEL SECURITY;
CREATE POLICY user_plans_read ON user_plans FOR SELECT USING (user_id = app_user_id() OR app_is_system());
CREATE POLICY user_plans_write ON user_plans USING (app_is_system()) WITH CHECK (app_is_system());

-- +goose Down
DROP TABLE user_plans;
