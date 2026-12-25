-- What the agent may write for a user, their own version of a letter, and the letter and CV each application went out with. Texts are
-- sealed with the user's key.

-- +goose Up
CREATE TABLE document_options (
  user_id   uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  tailor_cv boolean NOT NULL,
  letters   boolean NOT NULL
);
ALTER TABLE document_options ENABLE ROW LEVEL SECURITY;
ALTER TABLE document_options FORCE ROW LEVEL SECURITY;
CREATE POLICY document_options_tenant ON document_options USING (user_id = app_user_id() OR app_is_system()) WITH CHECK (user_id = app_user_id() OR app_is_system());

CREATE TABLE letter_edits (
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  job_id     bigint NOT NULL REFERENCES jobs (id) ON DELETE CASCADE,
  sealed     bytea NOT NULL,
  updated_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, job_id)
);
CREATE INDEX letter_edits_job ON letter_edits (job_id);
ALTER TABLE letter_edits ENABLE ROW LEVEL SECURITY;
ALTER TABLE letter_edits FORCE ROW LEVEL SECURITY;
CREATE POLICY letter_edits_tenant ON letter_edits USING (user_id = app_user_id() OR app_is_system()) WITH CHECK (user_id = app_user_id() OR app_is_system());

CREATE TABLE sent_documents (
  application_id uuid PRIMARY KEY REFERENCES applications (id) ON DELETE CASCADE,
  user_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  sealed         bytea NOT NULL,
  updated_at     timestamptz NOT NULL
);
CREATE INDEX sent_documents_user ON sent_documents (user_id);
ALTER TABLE sent_documents ENABLE ROW LEVEL SECURITY;
ALTER TABLE sent_documents FORCE ROW LEVEL SECURITY;
CREATE POLICY sent_documents_tenant ON sent_documents USING (user_id = app_user_id() OR app_is_system()) WITH CHECK (user_id = app_user_id() OR app_is_system());

-- +goose Down
DROP TABLE sent_documents;
DROP TABLE letter_edits;
DROP TABLE document_options;
