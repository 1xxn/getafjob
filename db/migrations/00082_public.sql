-- Visitors: a CV read before there is an account, sign-in with Google, and the weekly report.

-- +goose Up
-- One hour of a visitor's CV. id is the hash of a random token that only the visitor's cookie (or, sealed, their sign-up link)
-- holds; the token is also what the content is sealed with, so nobody else can read it, not even with the database and
-- the master key. UNLOGGED keeps it out of the write-ahead log.
CREATE UNLOGGED TABLE previews (
  id         bytea PRIMARY KEY CHECK (length(id) = 32),
  state      bytea NOT NULL CHECK (length(state) <= 262144),
  file       bytea NOT NULL CHECK (length(file) <= 6291456),
  expires_at timestamptz NOT NULL
);
CREATE INDEX previews_expires ON previews (expires_at);
ALTER TABLE previews ENABLE ROW LEVEL SECURITY;
ALTER TABLE previews FORCE ROW LEVEL SECURITY;
CREATE POLICY previews_system ON previews USING (app_is_system()) WITH CHECK (app_is_system());

-- Accounts elsewhere that sign a user in. subject is the provider's own ID of the account, never the address.
CREATE TABLE user_identities (
  provider   text NOT NULL CHECK (provider IN ('google')),
  subject    text NOT NULL CHECK (length(subject) BETWEEN 1 AND 255),
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL,
  PRIMARY KEY (provider, subject)
);
CREATE INDEX user_identities_user ON user_identities (user_id);
ALTER TABLE user_identities ENABLE ROW LEVEL SECURITY;
ALTER TABLE user_identities FORCE ROW LEVEL SECURITY;
CREATE POLICY user_identities_read ON user_identities FOR SELECT USING (user_id = app_user_id() OR app_is_system());
CREATE POLICY user_identities_write ON user_identities USING (app_is_system()) WITH CHECK (app_is_system());

-- The key to the visitor's CV, sealed under the token of the invitation: only who has the link can open it.
ALTER TABLE invitations ADD COLUMN cv bytea CHECK (length(cv) <= 256);

ALTER TABLE sessions DROP CONSTRAINT sessions_method_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_method_check CHECK (method IN ('invitation', 'magic_link', 'passkey', 'google'));

-- Who chose their mails before keeps them as they are; new users get the report until they switch it off.
ALTER TABLE notify_preferences ADD COLUMN email_weekly boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE notify_preferences DROP COLUMN email_weekly;
DELETE FROM sessions WHERE method = 'google';
ALTER TABLE sessions DROP CONSTRAINT sessions_method_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_method_check CHECK (method IN ('invitation', 'magic_link', 'passkey'));
DROP TABLE user_identities;
ALTER TABLE invitations DROP COLUMN cv;
DROP TABLE previews;
