-- Secrets the instance makes for itself, such as the key that signs web push messages: 32 bytes wrapped with the
-- master key. Only system transactions see them.

-- +goose Up
CREATE TABLE system_secrets (
  name          text PRIMARY KEY CHECK (length(name) BETWEEN 1 AND 60),
  master_key_id text NOT NULL,
  wrapped       bytea NOT NULL CHECK (length(wrapped) <= 200),
  created_at    timestamptz NOT NULL
);
ALTER TABLE system_secrets ENABLE ROW LEVEL SECURITY;
ALTER TABLE system_secrets FORCE ROW LEVEL SECURITY;
CREATE POLICY system_secrets_system ON system_secrets USING (app_is_system()) WITH CHECK (app_is_system());

-- +goose Down
DROP TABLE system_secrets;
