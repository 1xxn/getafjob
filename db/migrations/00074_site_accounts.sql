-- Accounts the agent created with employers' sites on a user's behalf: some application forms are only open to people
-- with an account. Login and password are sealed with the user's key; the site is the host, with the tenant where one
-- host serves many companies.

-- +goose Up
CREATE TABLE site_accounts (
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  site       text NOT NULL CHECK (length(site) BETWEEN 1 AND 300),
  sealed     bytea NOT NULL,
  works_at   timestamptz, -- when the site first took it; NULL: it may not exist there yet
  created_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, site)
);
ALTER TABLE site_accounts ENABLE ROW LEVEL SECURITY;
ALTER TABLE site_accounts FORCE ROW LEVEL SECURITY;
CREATE POLICY site_accounts_tenant ON site_accounts
  USING (user_id = app_user_id() OR app_is_system()) WITH CHECK (user_id = app_user_id() OR app_is_system());

-- +goose Down
DROP TABLE site_accounts;
