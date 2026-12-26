-- Plans for sale as versions: a new price or allowance is a new row and holds for new orders, a contract keeps the
-- version it was made with. The free plan is not here: its allowance is the setting free_per_month.
--
-- user_plans stays the place for what differs from the plan of a user: what an operator gave, now with reason and name.

-- +goose Up
SET LOCAL app.system = 'on';

CREATE TABLE plans (
  key         text NOT NULL CHECK (key ~ '^[a-z][a-z0-9_]{1,29}$' AND key <> 'free'),
  version     integer NOT NULL CHECK (version > 0),
  name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 40),
  per_month   integer NOT NULL CHECK (per_month BETWEEN 1 AND 100000),
  price_cents integer NOT NULL CHECK (price_cents BETWEEN 50 AND 1000000),
  valid_from  timestamptz NOT NULL,
  valid_until timestamptz, -- no longer for sale from then on
  created_by  uuid,        -- no reference: it stays when the account goes
  PRIMARY KEY (key, version)
);
ALTER TABLE plans ENABLE ROW LEVEL SECURITY;
ALTER TABLE plans FORCE ROW LEVEL SECURITY;
-- Everybody may read what is for sale.
CREATE POLICY plans_read ON plans FOR SELECT USING (true);
CREATE POLICY plans_write ON plans USING (app_is_system()) WITH CHECK (app_is_system());
INSERT INTO plans (key, version, name, per_month, price_cents, valid_from) VALUES
  ('plus', 1, 'Plus', 60, 1900, '2026-01-01'),
  ('pro', 1, 'Pro', 200, 3900, '2026-01-01');

ALTER TABLE billing_orders ADD COLUMN plan_version integer NOT NULL DEFAULT 1 CHECK (plan_version > 0);
ALTER TABLE billing_orders ALTER COLUMN plan_version DROP DEFAULT;
-- The version behind granted, which is what the customer has right now.
ALTER TABLE billing_subscriptions ADD COLUMN granted_version integer NOT NULL DEFAULT 1 CHECK (granted_version > 0);
ALTER TABLE billing_subscriptions ALTER COLUMN granted_version DROP DEFAULT;

ALTER TABLE user_plans
  ADD COLUMN reason   text NOT NULL DEFAULT '' CHECK (length(reason) <= 500),
  ADD COLUMN given_by text NOT NULL DEFAULT '' CHECK (length(given_by) <= 254);

-- +goose Down
ALTER TABLE user_plans DROP COLUMN given_by, DROP COLUMN reason;
ALTER TABLE billing_subscriptions DROP COLUMN granted_version;
ALTER TABLE billing_orders DROP COLUMN plan_version;
DROP TABLE plans;
