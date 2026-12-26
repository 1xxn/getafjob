-- Who may send, and places in a plan.
-- deleting_at: the account is being deleted. sending_stopped_at: its contract does not allow applications right now.
-- place_at: the application holds a place of its user's plan since then. It gets one when it is queued, loses it when it
-- stops for good, and a submit turns it into a use (submit_attempts). A queued application without one waits for the plan.

-- +goose Up
SET LOCAL app.system = 'on'; -- the updates below reach every user's rows, also when the owner is no superuser

ALTER TABLE users
  ADD COLUMN deleting_at        timestamptz,
  ADD COLUMN sending_stopped_at timestamptz;

-- The one answer to whether anything may go out for an account.
CREATE FUNCTION may_send(account uuid) RETURNS boolean LANGUAGE sql STABLE
  AS $$ SELECT EXISTS (SELECT 1 FROM users u WHERE u.id = account AND u.disabled_at IS NULL AND u.deleting_at IS NULL
    AND u.sending_stopped_at IS NULL) $$;

ALTER TABLE applications ADD COLUMN place_at timestamptz;
UPDATE applications SET place_at = updated_at
WHERE state IN ('queued', 'running', 'needs_input')
  OR state IN ('parked', 'failed') AND (retry_at IS NOT NULL OR approval_asked_at IS NOT NULL AND approved_at IS NULL);
CREATE INDEX applications_place ON applications (user_id) WHERE place_at IS NOT NULL;
CREATE INDEX applications_no_place ON applications (user_id) WHERE state = 'queued' AND place_at IS NULL;

-- +goose Down
DROP INDEX applications_no_place;
DROP INDEX applications_place;
ALTER TABLE applications DROP COLUMN place_at;
DROP FUNCTION may_send(uuid);
ALTER TABLE users DROP COLUMN sending_stopped_at, DROP COLUMN deleting_at;
