-- Mails replace the status suggestions: a suggestion becomes a mail read from the user's mailbox. The sealed data has the
-- same purpose and fields, so it is copied as it is. Suggestions from before sealing are dropped with their plain data.

-- +goose Up
INSERT INTO mail_messages (id, user_id, application_id, via, kind, unsure, state, sealed, is_read, at, created_at)
SELECT id, user_id, application_id, 'mailbox', CASE WHEN category IN ('received', 'rejection', 'invitation') THEN category ELSE 'other' END,
  status = 'pending', '', sealed, true, message_date, created_at
FROM tracking_suggestions WHERE sealed IS NOT NULL;
DROP TABLE tracking_suggestions;
DROP FUNCTION notify_suggestion();

-- A mail reaches open pages live. The payload holds ids only, never what the mail says.
-- +goose StatementBegin
CREATE FUNCTION notify_mail() RETURNS trigger
  LANGUAGE plpgsql
  SET search_path = pg_catalog
AS $$
BEGIN
  IF NEW.is_read AND (TG_OP = 'INSERT' OR NOT OLD.is_read OR OLD.application_id IS DISTINCT FROM NEW.application_id) THEN
    PERFORM pg_notify('getafjob_events', json_build_object(
      'user', NEW.user_id, 'topic', 'mail', 'app', NEW.application_id, 'event', 'mail'
    )::text);
  END IF;
  RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER mail_messages_notify AFTER INSERT OR UPDATE ON mail_messages
  FOR EACH ROW EXECUTE FUNCTION notify_mail();

-- +goose Down
DROP TRIGGER mail_messages_notify ON mail_messages;
DROP FUNCTION notify_mail();
CREATE TABLE tracking_suggestions (
    id uuid NOT NULL PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    application_id uuid NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    message_uid bigint NOT NULL,
    message_id text,
    message_from text NOT NULL,
    message_subject text NOT NULL,
    message_date timestamptz NOT NULL,
    category text NOT NULL,
    suggested_state text NOT NULL,
    reasons jsonb NOT NULL DEFAULT '[]',
    status text NOT NULL DEFAULT 'pending',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    sealed bytea CHECK (sealed IS NULL OR length(sealed) <= 16384),
    UNIQUE (user_id, application_id, message_uid)
);
CREATE INDEX tracking_suggestions_user_status ON tracking_suggestions (user_id, status);
CREATE INDEX tracking_suggestions_app ON tracking_suggestions (application_id);
ALTER TABLE tracking_suggestions ENABLE ROW LEVEL SECURITY;
ALTER TABLE tracking_suggestions FORCE ROW LEVEL SECURITY;
CREATE POLICY tracking_suggestions_tenant ON tracking_suggestions
    USING (user_id = app_user_id() OR app_is_system())
    WITH CHECK (user_id = app_user_id() OR app_is_system());
-- +goose StatementBegin
CREATE FUNCTION notify_suggestion() RETURNS trigger
  LANGUAGE plpgsql
  SET search_path = pg_catalog
AS $$
BEGIN
  PERFORM pg_notify('getafjob_events', json_build_object(
    'user', NEW.user_id, 'topic', 'suggestion', 'app', NEW.application_id, 'event', 'suggestion'
  )::text);
  RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER tracking_suggestions_notify AFTER INSERT ON tracking_suggestions
  FOR EACH ROW EXECUTE FUNCTION notify_suggestion();
