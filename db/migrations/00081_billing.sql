-- Plans a user pays for (Stripe). The plans themselves live in code (internal/billing/plans.go). user_plans stays the
-- one place the monthly limit is read from; source says who wrote the row, and billing never overwrites what an admin
-- gave. Every row here follows from what Stripe answers, so an event may come twice, late or out of order.

-- +goose Up
ALTER TABLE user_plans ADD COLUMN source text NOT NULL DEFAULT 'admin' CHECK (source IN ('admin', 'billing'));

CREATE TABLE billing_customers (
  user_id     uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  customer_id text NOT NULL UNIQUE CHECK (length(customer_id) BETWEEN 1 AND 255),
  created_at  timestamptz NOT NULL
);
ALTER TABLE billing_customers ENABLE ROW LEVEL SECURITY;
ALTER TABLE billing_customers FORCE ROW LEVEL SECURITY;
CREATE POLICY billing_customers_read ON billing_customers FOR SELECT USING (user_id = app_user_id() OR app_is_system());
CREATE POLICY billing_customers_write ON billing_customers USING (app_is_system()) WITH CHECK (app_is_system());

-- An order: which plan at which price, which texts applied, and that the user asked to start before the withdrawal
-- period ends. completed_at is when the contract began, mailed_at when its confirmation went out.
CREATE TABLE billing_orders (
  id                 uuid PRIMARY KEY,
  user_id            uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  plan               text NOT NULL CHECK (length(plan) <= 40),
  price_cents        integer NOT NULL CHECK (price_cents > 0),
  terms_version      text NOT NULL CHECK (length(terms_version) BETWEEN 1 AND 40),
  start_now_at       timestamptz NOT NULL,
  session_id         text UNIQUE CHECK (length(session_id) <= 255),
  subscription_id    text CHECK (length(subscription_id) <= 255),
  created_at         timestamptz NOT NULL,
  completed_at       timestamptz,
  mailed_at          timestamptz,
  withdrawn_at       timestamptz
);
CREATE INDEX billing_orders_user ON billing_orders (user_id, created_at DESC);
ALTER TABLE billing_orders ENABLE ROW LEVEL SECURITY;
ALTER TABLE billing_orders FORCE ROW LEVEL SECURITY;
CREATE POLICY billing_orders_read ON billing_orders FOR SELECT USING (user_id = app_user_id() OR app_is_system());
CREATE POLICY billing_orders_write ON billing_orders USING (app_is_system()) WITH CHECK (app_is_system());

-- The subscription as Stripe has it. plan is what renews, granted what the user has until period_end: after a change to
-- a smaller plan they keep the larger one they paid for. grace_until: a payment failed, the plan goes on until then.
CREATE TABLE billing_subscriptions (
  user_id         uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  subscription_id text NOT NULL UNIQUE CHECK (length(subscription_id) <= 255),
  plan            text NOT NULL CHECK (length(plan) <= 40),
  granted         text NOT NULL CHECK (length(granted) <= 40),
  price_cents     integer NOT NULL CHECK (price_cents >= 0),
  status          text NOT NULL CHECK (status IN ('active', 'past_due', 'ended')),
  started_at      timestamptz NOT NULL,
  period_start    timestamptz NOT NULL,
  period_end      timestamptz NOT NULL,
  ends_at         timestamptz,
  grace_until     timestamptz,
  synced_at       timestamptz NOT NULL
);
CREATE INDEX billing_subscriptions_period ON billing_subscriptions (period_end) WHERE status <> 'ended';
ALTER TABLE billing_subscriptions ENABLE ROW LEVEL SECURITY;
ALTER TABLE billing_subscriptions FORCE ROW LEVEL SECURITY;
CREATE POLICY billing_subscriptions_read ON billing_subscriptions FOR SELECT USING (user_id = app_user_id() OR app_is_system());
CREATE POLICY billing_subscriptions_write ON billing_subscriptions USING (app_is_system()) WITH CHECK (app_is_system());

-- Webhook calls, each once. Only what is needed to ask Stripe for the current state, never the content.
CREATE TABLE billing_events (
  id              text PRIMARY KEY CHECK (length(id) BETWEEN 1 AND 255),
  type            text NOT NULL CHECK (length(type) <= 100),
  customer_id     text NOT NULL CHECK (length(customer_id) <= 255),
  subscription_id text NOT NULL CHECK (length(subscription_id) <= 255),
  received_at     timestamptz NOT NULL,
  processed_at    timestamptz
);
CREATE INDEX billing_events_open ON billing_events (received_at) WHERE processed_at IS NULL;
ALTER TABLE billing_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE billing_events FORCE ROW LEVEL SECURITY;
CREATE POLICY billing_events_system ON billing_events USING (app_is_system()) WITH CHECK (app_is_system());

-- Cancellations and withdrawals as they were declared, also by people who were not signed in. sealed holds name,
-- address and text under the instance's own key; user_id is set once the declaration belongs to an account.
CREATE TABLE billing_declarations (
  id           uuid PRIMARY KEY,
  user_id      uuid REFERENCES users (id) ON DELETE CASCADE,
  kind         text NOT NULL CHECK (kind IN ('cancel', 'withdraw')),
  sealed       bytea NOT NULL CHECK (length(sealed) <= 16384),
  received_at  timestamptz NOT NULL,
  ends_at      timestamptz,
  refund_cents integer NOT NULL DEFAULT 0 CHECK (refund_cents >= 0),
  mailed_at    timestamptz
);
CREATE INDEX billing_declarations_open ON billing_declarations (received_at) WHERE mailed_at IS NULL;
ALTER TABLE billing_declarations ENABLE ROW LEVEL SECURITY;
ALTER TABLE billing_declarations FORCE ROW LEVEL SECURITY;
CREATE POLICY billing_declarations_read ON billing_declarations FOR SELECT USING (user_id = app_user_id() OR app_is_system());
CREATE POLICY billing_declarations_write ON billing_declarations USING (app_is_system()) WITH CHECK (app_is_system());

-- +goose Down
DROP TABLE billing_declarations;
DROP TABLE billing_events;
DROP TABLE billing_subscriptions;
DROP TABLE billing_orders;
DROP TABLE billing_customers;
ALTER TABLE user_plans DROP COLUMN source;
