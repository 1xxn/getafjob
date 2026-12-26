-- Another e-mail address for an account, and which text of the terms it agreed to.

-- +goose Up
SET LOCAL app.system = 'on';

-- A change waits for the link in the new mailbox. Once confirmed, the old one can take it back until undo_until; then
-- the row goes, and with it the old address.
CREATE TABLE email_changes (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  new_email    text NOT NULL CHECK (length(new_email) <= 254),
  old_email    text NOT NULL DEFAULT '' CHECK (length(old_email) <= 254),
  token_hash   bytea NOT NULL UNIQUE CHECK (length(token_hash) = 32),
  undo_hash    bytea UNIQUE CHECK (length(undo_hash) = 32),
  created_at   timestamptz NOT NULL,
  expires_at   timestamptz NOT NULL,
  confirmed_at timestamptz,
  undo_until   timestamptz
);
CREATE INDEX email_changes_user ON email_changes (user_id, created_at DESC);
ALTER TABLE email_changes ENABLE ROW LEVEL SECURITY;
ALTER TABLE email_changes FORCE ROW LEVEL SECURITY;
CREATE POLICY email_changes_read ON email_changes FOR SELECT USING (user_id = app_user_id() OR app_is_system());
CREATE POLICY email_changes_write ON email_changes USING (app_is_system()) WITH CHECK (app_is_system());

-- The terms as someone saw them when they agreed. The same text is stored once; it names the operator, never a user.
CREATE TABLE terms_texts (
  hash     bytea PRIMARY KEY CHECK (length(hash) = 32),
  version  text NOT NULL CHECK (length(version) BETWEEN 1 AND 40),
  locale   text NOT NULL CHECK (length(locale) <= 10),
  body     text NOT NULL CHECK (length(body) <= 200000),
  first_at timestamptz NOT NULL
);
ALTER TABLE terms_texts ENABLE ROW LEVEL SECURITY;
ALTER TABLE terms_texts FORCE ROW LEVEL SECURITY;
CREATE POLICY terms_texts_read ON terms_texts FOR SELECT USING (true);
CREATE POLICY terms_texts_write ON terms_texts USING (app_is_system()) WITH CHECK (app_is_system());

CREATE TABLE terms_accepted (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  version text NOT NULL CHECK (length(version) BETWEEN 1 AND 40),
  hash    bytea REFERENCES terms_texts (hash), -- nothing: agreed to before the text was kept
  at      timestamptz NOT NULL,
  PRIMARY KEY (user_id, version)
);
ALTER TABLE terms_accepted ENABLE ROW LEVEL SECURITY;
ALTER TABLE terms_accepted FORCE ROW LEVEL SECURITY;
CREATE POLICY terms_accepted_read ON terms_accepted FOR SELECT USING (user_id = app_user_id() OR app_is_system());
CREATE POLICY terms_accepted_write ON terms_accepted USING (app_is_system()) WITH CHECK (app_is_system());
INSERT INTO terms_accepted (user_id, version, at)
SELECT user_id, params ->> 'version', min(created_at) FROM audit_events
WHERE code = 'identity.terms_accepted' AND user_id IS NOT NULL AND length(params ->> 'version') BETWEEN 1 AND 40 GROUP BY 1, 2;

-- +goose Down
DROP TABLE terms_accepted;
DROP TABLE terms_texts;
DROP TABLE email_changes;
