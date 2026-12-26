-- What running the service needs: a hold on sending that leaves the site open, a role of its own for the backup, and
-- what each kind of backup did.

-- +goose Up
-- While a row is here, no application starts. deploy/restore.sh sets one ('restore'), so that nothing goes out before
-- somebody had a look; the operator can set one, too.
CREATE TABLE sending_holds (
  reason text PRIMARY KEY CHECK (reason IN ('restore', 'operator')),
  since  timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE sending_holds ENABLE ROW LEVEL SECURITY;
ALTER TABLE sending_holds FORCE ROW LEVEL SECURITY;
CREATE POLICY sending_holds_system ON sending_holds USING (app_is_system()) WITH CHECK (app_is_system());

-- A row says when a kind of backup ended; error is empty when it worked.
--   dump:  all tables without the keys of the accounts   keys: these keys, kept for a week only
--   base:  copy of the whole cluster                     wal:  the log of changes since then, every few minutes
--   files: documents, pictures and mails                 check: a restore of the newest backup into an empty cluster
ALTER TABLE backups
  ADD COLUMN kind  text NOT NULL DEFAULT 'dump' CHECK (kind IN ('dump', 'keys', 'base', 'wal', 'files', 'check')),
  ADD COLUMN error text NOT NULL DEFAULT '' CHECK (length(error) <= 2000),
  ADD COLUMN note  text NOT NULL DEFAULT '' CHECK (length(note) <= 2000);
CREATE INDEX backups_kind ON backups (kind, finished_at DESC);

-- Notes the end of a backup. The role of the backup may call this and write nothing else. The log is saved every few
-- minutes, so one good row of it is enough.
-- +goose StatementBegin
CREATE FUNCTION note_backup(kind text, bytes bigint, note text, error text) RETURNS void
  LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  DELETE FROM backups b WHERE b.finished_at < now() - interval '60 days'
    OR (note_backup.kind = 'wal' AND note_backup.error = '' AND b.kind = 'wal' AND b.error = '');
  INSERT INTO backups (kind, bytes, note, error) VALUES (note_backup.kind, note_backup.bytes, note_backup.note, note_backup.error);
$$;
-- +goose StatementEnd
REVOKE EXECUTE ON FUNCTION note_backup FROM PUBLIC;

-- The backup reads everything and follows the log of changes, but changes nothing. migrate sets the password.
-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'getafjob_backup') THEN
    CREATE ROLE getafjob_backup NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE REPLICATION BYPASSRLS;
  END IF;
END
$$;
-- +goose StatementEnd
GRANT pg_read_all_data TO getafjob_backup;
GRANT EXECUTE ON FUNCTION note_backup TO getafjob_backup;

-- +goose Down
DROP FUNCTION note_backup;
DELETE FROM backups WHERE kind <> 'dump' OR error <> '';
ALTER TABLE backups DROP COLUMN kind, DROP COLUMN error, DROP COLUMN note;
DROP TABLE sending_holds;
