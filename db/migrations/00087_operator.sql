-- What the operator changes while the service runs, and the log of what operators do. Roles: owner (everything) and
-- support (customers, applications, messages) replace admin.

-- +goose Up
SET LOCAL app.system = 'on'; -- the updates below reach every user's rows, also when the owner is no superuser

ALTER TABLE users DROP CONSTRAINT users_role_check;
UPDATE users SET role = 'owner' WHERE role = 'admin';
ALTER TABLE users ADD CONSTRAINT users_role_check CHECK (role IN ('owner', 'support', 'user'));
ALTER TABLE invitations DROP CONSTRAINT invitations_role_check;
UPDATE invitations SET role = 'owner' WHERE role = 'admin';
ALTER TABLE invitations ADD CONSTRAINT invitations_role_check CHECK (role IN ('owner', 'support', 'user'));
CREATE INDEX users_operators ON users (role) WHERE role <> 'user';

-- Only what differs from the environment has a row.
CREATE TABLE settings (
  key        text PRIMARY KEY CHECK (length(key) <= 60),
  value      jsonb NOT NULL CHECK (length(value::text) <= 8000),
  changed_at timestamptz NOT NULL,
  changed_by uuid, -- no reference: it stays when the account goes
  by_name    text NOT NULL DEFAULT '' CHECK (length(by_name) <= 254)
);
ALTER TABLE settings ENABLE ROW LEVEL SECURITY;
ALTER TABLE settings FORCE ROW LEVEL SECURITY;
CREATE POLICY settings_system ON settings USING (app_is_system()) WITH CHECK (app_is_system());

-- Append only, without references: an entry stays when the account of who acted or of whom it was about is deleted.
-- Who acted is kept by name and address, whom it was about only as an ID.
CREATE TABLE operator_log (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  at          timestamptz NOT NULL,
  source      text NOT NULL CHECK (source IN ('console', 'command', 'system')),
  actor       uuid,
  actor_name  text NOT NULL DEFAULT '' CHECK (length(actor_name) <= 200),
  actor_email text NOT NULL DEFAULT '' CHECK (length(actor_email) <= 254),
  code        text NOT NULL CHECK (code ~ '^[a-z][a-z0-9_.]{1,63}$'),
  subject     uuid,
  details     jsonb NOT NULL DEFAULT '{}' CHECK (length(details::text) <= 16384)
);
CREATE INDEX operator_log_subject ON operator_log (subject, id DESC) WHERE subject IS NOT NULL;
CREATE INDEX operator_log_code ON operator_log (code, id DESC);
ALTER TABLE operator_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE operator_log FORCE ROW LEVEL SECURITY;
CREATE POLICY operator_log_read ON operator_log FOR SELECT USING (app_is_system());
CREATE POLICY operator_log_add ON operator_log FOR INSERT WITH CHECK (app_is_system());
REVOKE UPDATE, DELETE ON operator_log FROM getafjob_app;

INSERT INTO operator_log (at, source, actor, actor_name, actor_email, code, subject, details)
SELECT a.created_at, 'console', a.user_id, coalesce(u.display_name, ''), coalesce(u.email::text, ''),
  replace(a.code, 'identity.', 'admin.'),
  CASE WHEN a.params ->> 'user' ~ '^[0-9a-f-]{36}$' THEN (a.params ->> 'user')::uuid END, a.params - 'user'
FROM audit_events a LEFT JOIN users u ON u.id = a.user_id
WHERE a.actor = 'admin' AND (a.code LIKE 'admin.%' OR a.code = 'identity.invitation_created') ORDER BY a.id;

-- One mailbox is one person: what follows a plus does not count, and Google ignores dots.
-- +goose StatementBegin
CREATE FUNCTION address_key(address text) RETURNS text LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
  SELECT CASE WHEN domain IN ('gmail.com', 'googlemail.com') THEN replace(box, '.', '') || '@gmail.com'
         ELSE box || '@' || domain END
  FROM (SELECT coalesce(nullif(split_part(split_part(lower(address), '@', 1), '+', 1), ''), split_part(lower(address), '@', 1)) AS box,
               split_part(lower(address), '@', 2) AS domain) p
$$;
-- +goose StatementEnd
ALTER TABLE users ADD COLUMN address_key text GENERATED ALWAYS AS (address_key(email::text)) STORED;
CREATE INDEX users_address_key ON users (address_key);

-- For 30 days after a deletion: what the address had used of the free allowance, under a keyed hash that says nothing
-- without the instance's secret. Who comes back goes on where they stopped.
CREATE TABLE deleted_addresses (
  hash       bytea PRIMARY KEY CHECK (length(hash) = 32),
  since      timestamptz NOT NULL, -- the first account of the address
  sent       integer NOT NULL CHECK (sent >= 0),
  deleted_at timestamptz NOT NULL
);
CREATE INDEX deleted_addresses_at ON deleted_addresses (deleted_at);
ALTER TABLE deleted_addresses ENABLE ROW LEVEL SECURITY;
ALTER TABLE deleted_addresses FORCE ROW LEVEL SECURITY;
CREATE POLICY deleted_addresses_system ON deleted_addresses USING (app_is_system()) WITH CHECK (app_is_system());

CREATE TABLE returned_users (
  user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  since   timestamptz NOT NULL, -- of the first account: the first month is not given twice
  sent    integer NOT NULL CHECK (sent >= 0),
  until   timestamptz NOT NULL  -- then what was sent before no longer counts
);
ALTER TABLE returned_users ENABLE ROW LEVEL SECURITY;
ALTER TABLE returned_users FORCE ROW LEVEL SECURITY;
CREATE POLICY returned_users_read ON returned_users FOR SELECT USING (user_id = app_user_id() OR app_is_system());
CREATE POLICY returned_users_write ON returned_users USING (app_is_system()) WITH CHECK (app_is_system());

-- +goose Down
SET LOCAL app.system = 'on';
DROP TABLE returned_users;
DROP TABLE deleted_addresses;
ALTER TABLE users DROP COLUMN address_key;
DROP FUNCTION address_key(text);
DROP TABLE operator_log;
DROP TABLE settings;
DROP INDEX users_operators;
ALTER TABLE invitations DROP CONSTRAINT invitations_role_check;
DELETE FROM invitations WHERE role = 'support';
UPDATE invitations SET role = 'admin' WHERE role = 'owner';
ALTER TABLE invitations ADD CONSTRAINT invitations_role_check CHECK (role IN ('admin', 'user'));
ALTER TABLE users DROP CONSTRAINT users_role_check;
UPDATE users SET role = 'user' WHERE role = 'support';
UPDATE users SET role = 'admin' WHERE role = 'owner';
ALTER TABLE users ADD CONSTRAINT users_role_check CHECK (role IN ('admin', 'user'));
