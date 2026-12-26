-- name: CustomerID :one
SELECT customer_id FROM billing_customers WHERE user_id = $1;

-- name: SaveCustomer :exec
INSERT INTO billing_customers (user_id, customer_id, created_at) VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET customer_id = EXCLUDED.customer_id;

-- name: UserByCustomer :one
SELECT user_id FROM billing_customers WHERE customer_id = $1;

-- name: AddOrder :exec
INSERT INTO billing_orders (id, user_id, plan, price_cents, terms_version, start_now_at, created_at, plan_version)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: SetSession :exec
UPDATE billing_orders SET session_id = $2 WHERE id = $1;

-- name: OpenOrders :many
SELECT * FROM billing_orders
WHERE user_id = $1 AND completed_at IS NULL AND session_id IS NOT NULL AND created_at > sqlc.arg(since)
ORDER BY created_at DESC LIMIT 20;

-- name: GetOrder :one
SELECT * FROM billing_orders WHERE id = $1;

-- name: UserOrders :many
SELECT * FROM billing_orders WHERE user_id = $1 AND completed_at IS NOT NULL ORDER BY completed_at;

-- name: UserDeclarations :many
SELECT * FROM billing_declarations WHERE user_id = $1 ORDER BY received_at;

-- name: LastOrder :one
SELECT * FROM billing_orders WHERE user_id = $1 AND completed_at IS NOT NULL ORDER BY completed_at DESC LIMIT 1;

-- name: CompleteOrder :execrows
UPDATE billing_orders SET completed_at = $3, subscription_id = $2 WHERE id = $1 AND completed_at IS NULL;

-- name: OrderMailed :exec
UPDATE billing_orders SET mailed_at = $2 WHERE id = $1;

-- name: OrderWithdrawn :exec
UPDATE billing_orders SET withdrawn_at = $2 WHERE id = $1 AND withdrawn_at IS NULL;

-- name: CountWithdrawals :one
SELECT count(*) FROM billing_orders WHERE user_id = $1 AND withdrawn_at > $2;

-- name: UnmailedOrders :many
SELECT * FROM billing_orders WHERE completed_at < sqlc.arg(before) AND mailed_at IS NULL ORDER BY completed_at LIMIT 100;

-- name: GetSubscription :one
SELECT s.*, c.customer_id FROM billing_subscriptions s JOIN billing_customers c ON c.user_id = s.user_id WHERE s.user_id = $1;

-- name: SaveSubscription :exec
INSERT INTO billing_subscriptions (user_id, subscription_id, plan, granted, price_cents, status, started_at, period_start,
  period_end, ends_at, grace_until, synced_at, granted_version)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
ON CONFLICT (user_id) DO UPDATE SET subscription_id = EXCLUDED.subscription_id, plan = EXCLUDED.plan, granted = EXCLUDED.granted, granted_version = EXCLUDED.granted_version,
  price_cents = EXCLUDED.price_cents, status = EXCLUDED.status, started_at = EXCLUDED.started_at,
  period_start = EXCLUDED.period_start, period_end = EXCLUDED.period_end, ends_at = EXCLUDED.ends_at,
  grace_until = EXCLUDED.grace_until, synced_at = EXCLUDED.synced_at
WHERE billing_subscriptions.synced_at <= EXCLUDED.synced_at;

-- name: DueSubscriptions :many
SELECT subscription_id FROM billing_subscriptions
WHERE status <> 'ended' AND (period_end < sqlc.arg(at)::timestamptz OR grace_until < sqlc.arg(at)::timestamptz
  OR ends_at < sqlc.arg(at)::timestamptz)
ORDER BY period_end LIMIT 200;

-- name: Grant :exec
-- What an admin gave stays as long as it runs.
INSERT INTO user_plans (user_id, per_month, until, updated_at, source) VALUES ($1, $2, $3, $4, 'billing')
ON CONFLICT (user_id) DO UPDATE SET per_month = EXCLUDED.per_month, until = EXCLUDED.until, updated_at = EXCLUDED.updated_at,
  source = 'billing'
WHERE user_plans.source = 'billing' OR user_plans.until <= EXCLUDED.updated_at;

-- name: Revoke :exec
DELETE FROM user_plans WHERE user_id = $1 AND source = 'billing';

-- name: AddEvent :one
-- A call that came before leaves its row as it is; the answer says whether it is worked off.
INSERT INTO billing_events (id, type, customer_id, subscription_id, received_at) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (id) DO UPDATE SET id = EXCLUDED.id
RETURNING (processed_at IS NOT NULL)::boolean AS done;

-- name: GetEvent :one
SELECT * FROM billing_events WHERE id = $1;

-- name: EventDone :exec
UPDATE billing_events SET processed_at = $2 WHERE id = $1;

-- name: OpenEvents :many
SELECT id FROM billing_events WHERE processed_at IS NULL AND received_at < $1 ORDER BY received_at LIMIT 200;

-- name: AddDeclaration :exec
INSERT INTO billing_declarations (id, user_id, kind, sealed, received_at) VALUES ($1, $2, $3, $4, $5);

-- name: GetDeclaration :one
SELECT * FROM billing_declarations WHERE id = $1;

-- name: DeclarationRun :exec
UPDATE billing_declarations SET user_id = $2, ends_at = $3, refund_cents = $4 WHERE id = $1;

-- name: DeclarationMailed :exec
UPDATE billing_declarations SET mailed_at = $2 WHERE id = $1;

-- name: WaitingDeclarations :many
-- Of the signed-in user or a cancellation: nothing but a failure keeps them open. A withdrawal of someone who was not
-- signed in waits for the operator until ends_at is set.
SELECT id FROM billing_declarations
WHERE mailed_at IS NULL AND user_id IS NOT NULL AND received_at < $1 AND (kind = 'cancel' OR ends_at IS NOT NULL)
ORDER BY received_at LIMIT 100;

-- name: OpenDeclarations :many
SELECT * FROM billing_declarations WHERE ends_at IS NULL ORDER BY received_at LIMIT 100;

-- name: SubscriptionNumbers :many
SELECT plan, count(*) AS contracts, coalesce(sum(price_cents), 0)::bigint AS cents,
  count(*) FILTER (WHERE status = 'past_due') AS past_due, count(*) FILTER (WHERE ends_at IS NOT NULL) AS ending
FROM billing_subscriptions WHERE status <> 'ended' GROUP BY plan ORDER BY plan;

-- name: CountStuckEvents :one
SELECT count(*) FROM billing_events WHERE processed_at IS NULL AND received_at < $1;

-- name: PurgeEvents :exec
DELETE FROM billing_events WHERE processed_at < $1;

-- name: PurgeDeclarations :exec
-- Those that belong to no account; the others go with it.
DELETE FROM billing_declarations WHERE user_id IS NULL AND ends_at < $1;

-- name: CloseDeclaration :exec
UPDATE billing_declarations SET ends_at = $2, mailed_at = $2 WHERE id = $1 AND ends_at IS NULL;

-- name: Offers :many
SELECT * FROM plans ORDER BY key, version;
