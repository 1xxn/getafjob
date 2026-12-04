-- Alerts on new fitting jobs (#717, ADR 0039): by push and ntfy unless turned off, by mail only when chosen. A
-- user's alerts remember the newest job they covered, so a crawl does not announce again what a watch pass did.

-- +goose Up
ALTER TABLE notify_preferences
  ADD COLUMN new_jobs       boolean NOT NULL DEFAULT true,
  ADD COLUMN email_new_jobs boolean NOT NULL DEFAULT false;

CREATE TABLE notify_new_jobs (
  user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  through bigint NOT NULL
);

ALTER TABLE notify_new_jobs ENABLE ROW LEVEL SECURITY;
ALTER TABLE notify_new_jobs FORCE ROW LEVEL SECURITY;

CREATE POLICY notify_new_jobs_tenant ON notify_new_jobs
  USING (user_id = app_user_id() OR app_is_system())
  WITH CHECK (user_id = app_user_id() OR app_is_system());

-- +goose Down
DROP TABLE notify_new_jobs;
ALTER TABLE notify_preferences DROP COLUMN email_new_jobs, DROP COLUMN new_jobs;
