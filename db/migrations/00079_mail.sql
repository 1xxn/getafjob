-- The application mailbox: an address per user for employers, and every mail to and from them. What a mail says is
-- sealed with the user's key; the plain columns hold only what is sorted and counted. The original with its attachments
-- lies sealed in the file store for at most 30 days.

-- +goose Up
CREATE TABLE mail_addresses (
  user_id         uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  local_part      text NOT NULL UNIQUE CHECK (local_part ~ '^[a-z0-9.]{3,64}$'),
  in_forms        boolean NOT NULL DEFAULT true,
  auto_follow_up  boolean NOT NULL DEFAULT false,
  created_at      timestamptz NOT NULL
);
ALTER TABLE mail_addresses ENABLE ROW LEVEL SECURITY;
ALTER TABLE mail_addresses FORCE ROW LEVEL SECURITY;
CREATE POLICY mail_addresses_tenant ON mail_addresses
  USING (user_id = app_user_id() OR app_is_system())
  WITH CHECK (user_id = app_user_id() OR app_is_system());

-- An address is never given out twice, also not after its account is gone: only a hash of it stays.
CREATE TABLE mail_address_hashes (
  hash bytea PRIMARY KEY CHECK (length(hash) = 32)
);
ALTER TABLE mail_address_hashes ENABLE ROW LEVEL SECURITY;
ALTER TABLE mail_address_hashes FORCE ROW LEVEL SECURITY;
CREATE POLICY mail_address_hashes_system ON mail_address_hashes USING (app_is_system()) WITH CHECK (app_is_system());

CREATE TABLE mail_messages (
  id              uuid PRIMARY KEY,
  user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  application_id  uuid REFERENCES applications (id) ON DELETE CASCADE,
  candidates      uuid[] NOT NULL DEFAULT '{}',
  outgoing        boolean NOT NULL DEFAULT false,
  via             text NOT NULL CHECK (via IN ('address', 'mailbox', 'app', 'reply')),
  folder          text NOT NULL DEFAULT 'inbox' CHECK (folder IN ('inbox', 'spam')),
  kind            text NOT NULL DEFAULT 'other',
  unsure          boolean NOT NULL DEFAULT false,
  slots           timestamptz[] NOT NULL DEFAULT '{}',
  deadline        timestamptz,
  agreed_at       timestamptz,
  -- What the mail made of the application and what it was before, for undo. Empty: nothing.
  state           text NOT NULL DEFAULT '',
  previous_state  text NOT NULL DEFAULT '',
  -- hash of the Message-ID: finds the same mail and the thread without telling either.
  hash            bytea,
  sealed          bytea NOT NULL CHECK (length(sealed) <= 1500000),
  has_file        boolean NOT NULL DEFAULT false,
  is_read         boolean NOT NULL DEFAULT false,
  code_waits      boolean NOT NULL DEFAULT false,
  delivery        text NOT NULL DEFAULT '' CHECK (delivery IN ('', 'pending', 'sent', 'failed')),
  at              timestamptz NOT NULL,
  created_at      timestamptz NOT NULL
);
CREATE UNIQUE INDEX mail_messages_hash ON mail_messages (user_id, hash) WHERE hash IS NOT NULL;
CREATE INDEX mail_messages_user ON mail_messages (user_id, at DESC);
CREATE INDEX mail_messages_application ON mail_messages (application_id, at);
CREATE INDEX mail_messages_code ON mail_messages (at) WHERE code_waits;
CREATE INDEX mail_messages_pending ON mail_messages (created_at) WHERE delivery = 'pending' OR NOT is_read;
CREATE INDEX mail_messages_file ON mail_messages (created_at) WHERE has_file;
-- One question to a silent company, never two.
CREATE UNIQUE INDEX mail_messages_follow_up ON mail_messages (application_id) WHERE outgoing AND kind = 'follow_up';
ALTER TABLE mail_messages ENABLE ROW LEVEL SECURITY;
ALTER TABLE mail_messages FORCE ROW LEVEL SECURITY;
CREATE POLICY mail_messages_tenant ON mail_messages
  USING (user_id = app_user_id() OR app_is_system())
  WITH CHECK (user_id = app_user_id() OR app_is_system());

-- +goose Down
DROP TABLE mail_messages;
DROP TABLE mail_address_hashes;
DROP TABLE mail_addresses;
