-- Open sign-up: a visitor asks for an account by e-mail and gets an invitation link. signups limits how often one
-- address or one client may ask; waitlist keeps addresses while the instance takes nobody new.

-- +goose Up
CREATE TABLE signups (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  email      citext NOT NULL CHECK (length(email) <= 254),
  client     bytea NOT NULL CHECK (length(client) = 32),
  created_at timestamptz NOT NULL
);
CREATE INDEX signups_email ON signups (email, created_at);
CREATE INDEX signups_client ON signups (client, created_at);
ALTER TABLE signups ENABLE ROW LEVEL SECURITY;
ALTER TABLE signups FORCE ROW LEVEL SECURITY;
CREATE POLICY signups_system ON signups USING (app_is_system()) WITH CHECK (app_is_system());

CREATE TABLE waitlist (
  email      citext PRIMARY KEY CHECK (length(email) <= 254),
  locale     text NOT NULL,
  created_at timestamptz NOT NULL,
  invited_at timestamptz
);
ALTER TABLE waitlist ENABLE ROW LEVEL SECURITY;
ALTER TABLE waitlist FORCE ROW LEVEL SECURITY;
CREATE POLICY waitlist_system ON waitlist USING (app_is_system()) WITH CHECK (app_is_system());

-- +goose Down
DROP TABLE waitlist;
DROP TABLE signups;
