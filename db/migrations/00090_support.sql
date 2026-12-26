-- Support: a conversation is a chat while both sides are there and a ticket when one is not. What somebody writes is
-- sealed, for users with their own key, for visitors with a key of the instance; the plain columns hold only what is
-- sorted and counted.

-- +goose Up
CREATE TABLE support_conversations (
  id               uuid PRIMARY KEY,
  number           bigint NOT NULL GENERATED ALWAYS AS IDENTITY (START WITH 1001) UNIQUE,
  user_id          uuid REFERENCES users (id) ON DELETE CASCADE,
  visitor          bytea CHECK (length(visitor) <= 4096), -- sealed name and address of somebody without an account
  locale           text NOT NULL CHECK (locale IN ('en', 'de')),
  topic            text NOT NULL CHECK (topic IN ('application', 'agent', 'account', 'billing', 'privacy', 'other')),
  application_id   uuid REFERENCES applications (id) ON DELETE SET NULL,
  -- unconfirmed: a visitor has not opened the link yet; new: nobody answered yet; us, them: who has to write next.
  state            text NOT NULL CHECK (state IN ('unconfirmed', 'new', 'us', 'them', 'done')),
  assigned_to      uuid REFERENCES users (id) ON DELETE SET NULL,
  opened_at        timestamptz NOT NULL,
  last_at          timestamptz NOT NULL,
  waiting_since    timestamptz, -- the first message of the customer that has no answer
  told_at          timestamptz, -- when the operators heard of it
  first_answer_at  timestamptz,
  closed_at        timestamptz,
  helpful          boolean,
  customer_read_at timestamptz NOT NULL,
  operator_read_at timestamptz NOT NULL,
  -- Keyed hashes against abuse; the one of the network goes after two days.
  address_hash     bytea CHECK (length(address_hash) = 32),
  network_hash     bytea CHECK (length(network_hash) = 32),
  CHECK ((user_id IS NULL) = (visitor IS NOT NULL))
);
CREATE INDEX support_conversations_user ON support_conversations (user_id, last_at DESC);
CREATE INDEX support_conversations_last ON support_conversations (state, last_at DESC);
CREATE INDEX support_conversations_waiting ON support_conversations (waiting_since) WHERE waiting_since IS NOT NULL;
CREATE INDEX support_conversations_opened ON support_conversations (opened_at);
CREATE INDEX support_conversations_application ON support_conversations (application_id);
ALTER TABLE support_conversations ENABLE ROW LEVEL SECURITY;
ALTER TABLE support_conversations FORCE ROW LEVEL SECURITY;
CREATE POLICY support_conversations_tenant ON support_conversations
  USING (user_id = app_user_id() OR app_is_system())
  WITH CHECK (user_id = app_user_id() OR app_is_system());

CREATE TABLE support_messages (
  id              uuid PRIMARY KEY,
  conversation_id uuid NOT NULL REFERENCES support_conversations (id) ON DELETE CASCADE,
  user_id         uuid REFERENCES users (id) ON DELETE CASCADE, -- the customer, as in the conversation
  kind            text NOT NULL CHECK (kind IN ('customer', 'operator', 'note', 'system')),
  actor           uuid REFERENCES users (id) ON DELETE SET NULL, -- the operator who wrote it
  sealed          bytea NOT NULL CHECK (length(sealed) <= 200000),
  at              timestamptz NOT NULL,
  -- The mail with an answer: it waits a moment, for somebody who is reading along needs none.
  mail            text NOT NULL DEFAULT '' CHECK (mail IN ('', 'pending', 'sent', 'read', 'failed')),
  mail_due        timestamptz,
  mail_tries      integer NOT NULL DEFAULT 0,
  mail_hash       bytea CHECK (length(mail_hash) = 32) -- of a mail that came in, so that it comes in once
);
CREATE INDEX support_messages_conversation ON support_messages (conversation_id, at);
CREATE INDEX support_messages_user ON support_messages (user_id, at);
CREATE INDEX support_messages_due ON support_messages (mail_due) WHERE mail = 'pending';
CREATE UNIQUE INDEX support_messages_mail ON support_messages (mail_hash) WHERE mail_hash IS NOT NULL;
ALTER TABLE support_messages ENABLE ROW LEVEL SECURITY;
ALTER TABLE support_messages FORCE ROW LEVEL SECURITY;
-- A customer never sees a note, and changes nothing that was said.
CREATE POLICY support_messages_read ON support_messages FOR SELECT
  USING (user_id = app_user_id() AND kind <> 'note' OR app_is_system());
CREATE POLICY support_messages_write ON support_messages FOR INSERT
  WITH CHECK (user_id = app_user_id() AND kind IN ('customer', 'system') AND actor IS NULL OR app_is_system());
CREATE POLICY support_messages_system ON support_messages USING (app_is_system()) WITH CHECK (app_is_system());

CREATE TABLE support_files (
  id              uuid PRIMARY KEY,
  message_id      uuid NOT NULL REFERENCES support_messages (id) ON DELETE CASCADE,
  conversation_id uuid NOT NULL REFERENCES support_conversations (id) ON DELETE CASCADE,
  user_id         uuid REFERENCES users (id) ON DELETE CASCADE,
  created_at      timestamptz NOT NULL
);
CREATE INDEX support_files_message ON support_files (message_id);
CREATE INDEX support_files_conversation ON support_files (conversation_id);
CREATE INDEX support_files_user ON support_files (user_id);
ALTER TABLE support_files ENABLE ROW LEVEL SECURITY;
ALTER TABLE support_files FORCE ROW LEVEL SECURITY;
CREATE POLICY support_files_tenant ON support_files
  USING (user_id = app_user_id() OR app_is_system())
  WITH CHECK (user_id = app_user_id() OR app_is_system());

-- The customer's permission to look at one application. Without a row that is still valid support sees states only.
CREATE TABLE support_looks (
  application_id uuid PRIMARY KEY REFERENCES applications (id) ON DELETE CASCADE,
  user_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  granted_at     timestamptz NOT NULL,
  until          timestamptz NOT NULL
);
CREATE INDEX support_looks_user ON support_looks (user_id);
ALTER TABLE support_looks ENABLE ROW LEVEL SECURITY;
ALTER TABLE support_looks FORCE ROW LEVEL SECURITY;
CREATE POLICY support_looks_tenant ON support_looks
  USING (user_id = app_user_id() OR app_is_system())
  WITH CHECK (user_id = app_user_id() OR app_is_system());

-- Who is ready to chat: their switch, and when their page was last connected.
CREATE TABLE support_presence (
  user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  here    boolean NOT NULL,
  seen_at timestamptz NOT NULL
);
ALTER TABLE support_presence ENABLE ROW LEVEL SECURITY;
ALTER TABLE support_presence FORCE ROW LEVEL SECURITY;
CREATE POLICY support_presence_system ON support_presence USING (app_is_system()) WITH CHECK (app_is_system());

-- Saved answers of the operators.
CREATE TABLE support_snippets (
  id         uuid PRIMARY KEY,
  title      text NOT NULL CHECK (length(title) BETWEEN 1 AND 120),
  text_en    text NOT NULL DEFAULT '' CHECK (length(text_en) <= 10000),
  text_de    text NOT NULL DEFAULT '' CHECK (length(text_de) <= 10000),
  changed_at timestamptz NOT NULL
);
ALTER TABLE support_snippets ENABLE ROW LEVEL SECURITY;
ALTER TABLE support_snippets FORCE ROW LEVEL SECURITY;
CREATE POLICY support_snippets_system ON support_snippets USING (app_is_system()) WITH CHECK (app_is_system());

-- +goose Down
DROP TABLE support_snippets;
DROP TABLE support_presence;
DROP TABLE support_looks;
DROP TABLE support_files;
DROP TABLE support_messages;
DROP TABLE support_conversations;
