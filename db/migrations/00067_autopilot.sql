-- The autopilot: one mandate instead of a confirmation per application. mandate_at is when the user allowed getafjob
-- to accept the consents a form requires and to confirm that their data is true; paused_at stops automatic runs.
-- An application remembers whether the user chose the job (wanted_at), whether they wait for it now (urgent), and when
-- a technical stop is tried again (retry_at). answer_resolutions keeps every value the server found for a form
-- question, sealed with the user's key, so an application never carries a value without its basis.

-- +goose Up
SET LOCAL app.system = 'on'; -- the updates below reach every user's rows, also when the owner is no superuser

-- "autonomous" used to ask before nearly every submit; from here on it sends. Nobody gets that by an update: they go on
-- as before and turn it on themselves.
UPDATE autonomy_settings SET level = 'approve' WHERE level = 'autonomous';

ALTER TABLE autonomy_settings
  ALTER COLUMN daily_limit SET DEFAULT 10,
  ADD COLUMN mandate_at timestamptz,
  ADD COLUMN paused_at  timestamptz;

ALTER TABLE applications
  ADD COLUMN wanted_at timestamptz,
  ADD COLUMN urgent    boolean  NOT NULL DEFAULT false,
  ADD COLUMN retries   smallint NOT NULL DEFAULT 0 CHECK (retries BETWEEN 0 AND 100),
  ADD COLUMN retry_at  timestamptz;
-- What the user started before this migration stays their own choice.
UPDATE applications a SET wanted_at = a.created_at
WHERE a.state IN ('queued', 'running', 'needs_input', 'parked', 'failed')
  AND EXISTS (SELECT 1 FROM application_events e WHERE e.application_id = a.id AND e.event IN ('queue', 'requeue') AND e.actor = 'user');
CREATE INDEX applications_retry ON applications (retry_at) WHERE retry_at IS NOT NULL;
CREATE INDEX runs_user ON runs (user_id, leased_at DESC);

-- void: certainly nothing was sent, because the form refused it or the user says so; the next submit may replace it.
ALTER TABLE submit_attempts DROP CONSTRAINT submit_attempts_outcome_check;
ALTER TABLE submit_attempts ADD CONSTRAINT submit_attempts_outcome_check
  CHECK (outcome IN ('submitted', 'unknown', 'not_sent', 'void'));

CREATE TABLE answer_resolutions (
  id             uuid PRIMARY KEY,
  user_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  application_id uuid NOT NULL REFERENCES applications (id) ON DELETE CASCADE,
  method         text NOT NULL CHECK (method IN ('consent', 'bank', 'derived', 'ai')),
  sealed         bytea NOT NULL CHECK (length(sealed) <= 65536),
  created_at     timestamptz NOT NULL
);
CREATE INDEX answer_resolutions_application ON answer_resolutions (application_id, id);
ALTER TABLE answer_resolutions ENABLE ROW LEVEL SECURITY;
ALTER TABLE answer_resolutions FORCE ROW LEVEL SECURITY;
CREATE POLICY answer_resolutions_tenant ON answer_resolutions
  USING (user_id = app_user_id() OR app_is_system())
  WITH CHECK (user_id = app_user_id() OR app_is_system());

-- +goose Down
DROP TABLE answer_resolutions;
UPDATE submit_attempts SET outcome = 'not_sent' WHERE outcome = 'void';
ALTER TABLE submit_attempts DROP CONSTRAINT submit_attempts_outcome_check;
ALTER TABLE submit_attempts ADD CONSTRAINT submit_attempts_outcome_check CHECK (outcome IN ('submitted', 'unknown', 'not_sent'));
DROP INDEX runs_user;
DROP INDEX applications_retry;
ALTER TABLE applications DROP COLUMN retry_at, DROP COLUMN retries, DROP COLUMN urgent, DROP COLUMN wanted_at;
ALTER TABLE autonomy_settings
  DROP COLUMN paused_at,
  DROP COLUMN mandate_at,
  ALTER COLUMN daily_limit SET DEFAULT 5;
