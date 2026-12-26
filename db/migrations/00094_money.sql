-- Money beyond a monthly plan: passes that end by themselves, coupons, refunds, the country of an order and the record
-- of contracts that stays when an account goes.
--
-- A pass is a row of billing_subscriptions like any other contract: subscription_id is then the payment at Stripe, days
-- its length and ends_at always set.

-- +goose Up
SET LOCAL app.system = 'on';

ALTER TABLE plans ADD COLUMN days integer NOT NULL DEFAULT 0 CHECK (days = 0 OR days BETWEEN 7 AND 366); -- 0: goes on month by month
INSERT INTO plans (key, version, name, per_month, price_cents, days, valid_from) VALUES ('plus90', 1, 'Plus', 60, 4500, 90, '2026-01-01');

-- Percent takes something off for some months (of a pass: once). Without percent the code gives months of a plan for
-- nothing: no contract, no payment, over by itself.
CREATE TABLE billing_coupons (
  code        text PRIMARY KEY CHECK (code ~ '^[A-Z0-9-]{3,40}$'),
  percent     integer CHECK (percent BETWEEN 1 AND 99),
  months      integer NOT NULL CHECK (months BETWEEN 1 AND 24),
  plan        text NOT NULL DEFAULT '' CHECK (length(plan) <= 40), -- the only one it holds for; empty: every one
  max_uses    integer NOT NULL DEFAULT 0 CHECK (max_uses >= 0),    -- 0: no limit
  used        integer NOT NULL DEFAULT 0 CHECK (used >= 0),        -- also by accounts that are gone
  note        text NOT NULL DEFAULT '' CHECK (length(note) <= 500),
  valid_until timestamptz,
  created_at  timestamptz NOT NULL,
  created_by  uuid, -- no reference: it stays when the account goes
  CHECK (percent IS NOT NULL OR plan <> '')
);
ALTER TABLE billing_coupons ENABLE ROW LEVEL SECURITY;
ALTER TABLE billing_coupons FORCE ROW LEVEL SECURITY;
CREATE POLICY billing_coupons_system ON billing_coupons USING (app_is_system()) WITH CHECK (app_is_system());

CREATE TABLE billing_coupon_uses (
  code    text NOT NULL REFERENCES billing_coupons (code),
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  used_at timestamptz NOT NULL,
  PRIMARY KEY (code, user_id)
);
CREATE INDEX billing_coupon_uses_user ON billing_coupon_uses (user_id);
ALTER TABLE billing_coupon_uses ENABLE ROW LEVEL SECURITY;
ALTER TABLE billing_coupon_uses FORCE ROW LEVEL SECURITY;
CREATE POLICY billing_coupon_uses_read ON billing_coupon_uses FOR SELECT USING (user_id = app_user_id() OR app_is_system());
CREATE POLICY billing_coupon_uses_write ON billing_coupon_uses USING (app_is_system()) WITH CHECK (app_is_system());

ALTER TABLE user_plans DROP CONSTRAINT user_plans_source_check;
ALTER TABLE user_plans ADD CONSTRAINT user_plans_source_check CHECK (source IN ('admin', 'billing', 'coupon'));

-- country is what the customer said, paid_country where the means of payment is from: together the evidence for the tax.
ALTER TABLE billing_orders
  ADD COLUMN country      text CHECK (country ~ '^[A-Z]{2}$'),
  ADD COLUMN paid_country text CHECK (paid_country ~ '^[A-Z]{2}$'),
  ADD COLUMN coupon       text NOT NULL DEFAULT '' CHECK (length(coupon) <= 40),
  ADD COLUMN percent      integer NOT NULL DEFAULT 0 CHECK (percent BETWEEN 0 AND 99),
  ADD COLUMN months       integer NOT NULL DEFAULT 0 CHECK (months BETWEEN 0 AND 24);

ALTER TABLE billing_subscriptions
  ADD COLUMN days           integer NOT NULL DEFAULT 0 CHECK (days >= 0),
  ADD COLUMN percent        integer NOT NULL DEFAULT 0 CHECK (percent BETWEEN 0 AND 100),
  ADD COLUMN discount_until timestamptz,
  -- The day of the last reminder: of an open payment 3, 7 or 12, of a pass that ends 1.
  ADD COLUMN reminded       smallint NOT NULL DEFAULT 0;
-- What a contract brings in a month, for the figures.
ALTER TABLE billing_subscriptions ADD COLUMN month_cents integer GENERATED ALWAYS AS (
  CASE WHEN days > 0 THEN price_cents * 30 / days ELSE price_cents * (100 - percent) / 100 END) STORED;

-- Every refund, whoever made it. It is written before Stripe is asked and has provider_id once Stripe took it.
CREATE TABLE billing_refunds (
  id          uuid PRIMARY KEY,
  user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  provider_id text UNIQUE CHECK (length(provider_id) <= 255),
  payment     text NOT NULL CHECK (length(payment) BETWEEN 1 AND 255),
  cents       integer NOT NULL CHECK (cents > 0),
  reason      text NOT NULL CHECK (reason IN ('withdrawal', 'double', 'change', 'goodwill', 'provider')),
  note        text NOT NULL DEFAULT '' CHECK (length(note) <= 500),
  by_id       uuid, -- no reference: it stays when the account goes
  created_at  timestamptz NOT NULL,
  failed_at   timestamptz,
  mailed_at   timestamptz
);
-- These happen once for a payment, however often the job runs.
CREATE UNIQUE INDEX billing_refunds_once ON billing_refunds (payment, reason) WHERE reason IN ('withdrawal', 'double', 'change');
CREATE INDEX billing_refunds_user ON billing_refunds (user_id, created_at DESC);
CREATE INDEX billing_refunds_open ON billing_refunds (created_at) WHERE provider_id IS NULL AND failed_at IS NULL;
ALTER TABLE billing_refunds ENABLE ROW LEVEL SECURITY;
ALTER TABLE billing_refunds FORCE ROW LEVEL SECURITY;
CREATE POLICY billing_refunds_read ON billing_refunds FOR SELECT USING (user_id = app_user_id() OR app_is_system());
CREATE POLICY billing_refunds_write ON billing_refunds USING (app_is_system()) WITH CHECK (app_is_system());

ALTER TABLE billing_events ADD COLUMN payment text NOT NULL DEFAULT '' CHECK (length(payment) <= 255);

-- What stays of the contracts of a deleted account until ends_at: sealed under a key of the instance. There is no link
-- to the account. mark (a keyed hash of its ID) keeps a second try of the deletion from writing it twice, finder (one of
-- the address) finds it for someone who names the address.
CREATE TABLE billing_archive (
  id         uuid PRIMARY KEY,
  mark       bytea NOT NULL UNIQUE,
  finder     bytea NOT NULL,
  sealed     bytea NOT NULL,
  created_at timestamptz NOT NULL,
  ends_at    timestamptz NOT NULL
);
CREATE INDEX billing_archive_finder ON billing_archive (finder);
CREATE INDEX billing_archive_ends ON billing_archive (ends_at);
ALTER TABLE billing_archive ENABLE ROW LEVEL SECURITY;
ALTER TABLE billing_archive FORCE ROW LEVEL SECURITY;
CREATE POLICY billing_archive_system ON billing_archive USING (app_is_system()) WITH CHECK (app_is_system());

-- +goose Down
SET LOCAL app.system = 'on';
DROP TABLE billing_archive;
ALTER TABLE billing_events DROP COLUMN payment;
DROP TABLE billing_refunds;
ALTER TABLE billing_subscriptions DROP COLUMN month_cents;
ALTER TABLE billing_subscriptions DROP COLUMN reminded, DROP COLUMN discount_until, DROP COLUMN percent, DROP COLUMN days;
ALTER TABLE billing_orders DROP COLUMN months, DROP COLUMN percent, DROP COLUMN coupon, DROP COLUMN paid_country, DROP COLUMN country;
DELETE FROM user_plans WHERE source = 'coupon';
ALTER TABLE user_plans DROP CONSTRAINT user_plans_source_check;
ALTER TABLE user_plans ADD CONSTRAINT user_plans_source_check CHECK (source IN ('admin', 'billing'));
DROP TABLE billing_coupon_uses;
DROP TABLE billing_coupons;
DELETE FROM plans WHERE days > 0;
ALTER TABLE plans DROP COLUMN days;
