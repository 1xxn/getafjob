-- name: CustomerID :one
SELECT customer_id FROM billing_customers WHERE user_id = $1;

-- name: SaveCustomer :exec
INSERT INTO billing_customers (user_id, customer_id, created_at) VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET customer_id = EXCLUDED.customer_id;

-- name: UserByCustomer :one
SELECT user_id FROM billing_customers WHERE customer_id = $1;

-- name: AddOrder :exec
INSERT INTO billing_orders (id, user_id, plan, price_cents, terms_version, start_now_at, created_at, plan_version, country, coupon, percent, months)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12);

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
UPDATE billing_orders SET completed_at = $3, subscription_id = $2, paid_country = $4 WHERE id = $1 AND completed_at IS NULL;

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
  period_end, ends_at, grace_until, synced_at, granted_version, days, percent, discount_until)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
ON CONFLICT (user_id) DO UPDATE SET subscription_id = EXCLUDED.subscription_id, plan = EXCLUDED.plan, granted = EXCLUDED.granted, granted_version = EXCLUDED.granted_version,
  price_cents = EXCLUDED.price_cents, status = EXCLUDED.status, started_at = EXCLUDED.started_at,
  period_start = EXCLUDED.period_start, period_end = EXCLUDED.period_end, ends_at = EXCLUDED.ends_at,
  grace_until = EXCLUDED.grace_until, synced_at = EXCLUDED.synced_at, days = EXCLUDED.days, percent = EXCLUDED.percent,
  discount_until = EXCLUDED.discount_until,
  -- Reminders start anew with another contract and with the next payment that fails.
  reminded = CASE WHEN billing_subscriptions.subscription_id = EXCLUDED.subscription_id
    AND billing_subscriptions.grace_until IS NOT DISTINCT FROM EXCLUDED.grace_until THEN billing_subscriptions.reminded ELSE 0 END
WHERE billing_subscriptions.synced_at <= EXCLUDED.synced_at;

-- name: DueSubscriptions :many
SELECT subscription_id FROM billing_subscriptions
WHERE status <> 'ended' AND (period_end < sqlc.arg(at)::timestamptz OR grace_until < sqlc.arg(at)::timestamptz
  OR ends_at < sqlc.arg(at)::timestamptz)
ORDER BY period_end LIMIT 200;

-- name: Grant :exec
-- What an admin gave stays as long as it runs; what a code gave makes way for a contract.
INSERT INTO user_plans (user_id, per_month, until, updated_at, source) VALUES ($1, $2, $3, $4, 'billing')
ON CONFLICT (user_id) DO UPDATE SET per_month = EXCLUDED.per_month, until = EXCLUDED.until, updated_at = EXCLUDED.updated_at,
  source = 'billing'
WHERE user_plans.source <> 'admin' OR user_plans.until <= EXCLUDED.updated_at;

-- name: Revoke :exec
DELETE FROM user_plans WHERE user_id = $1 AND source = 'billing';

-- name: AddEvent :one
-- A call that came before leaves its row as it is; the answer says whether it is worked off.
INSERT INTO billing_events (id, type, customer_id, subscription_id, received_at, payment) VALUES ($1, $2, $3, $4, $5, $6)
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
SELECT plan, count(*) AS contracts, coalesce(sum(month_cents), 0)::bigint AS cents,
  count(*) FILTER (WHERE status = 'past_due') AS past_due, count(*) FILTER (WHERE ends_at IS NOT NULL AND days = 0) AS ending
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

-- name: PlanVersions :many
-- Every version with the contracts that have it, for the operator.
SELECT p.*, (SELECT count(*) FROM billing_subscriptions s WHERE s.granted = p.key AND s.granted_version = p.version AND s.status <> 'ended') AS contracts
FROM plans p ORDER BY p.key, p.version DESC;

-- name: LockPlans :exec
SELECT pg_advisory_xact_lock(hashtext('billing plans'));

-- name: AddPlan :exec
INSERT INTO plans (key, version, name, per_month, price_cents, days, valid_from, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: EndPlan :execrows
UPDATE plans SET valid_until = sqlc.arg(at)::timestamptz WHERE key = $1 AND (valid_until IS NULL OR valid_until > sqlc.arg(at)::timestamptz);

-- name: Allowed :one
-- What the user has without a contract: from the operator or from a code.
SELECT per_month, until, source FROM user_plans
WHERE user_id = $1 AND source <> 'billing' AND (until IS NULL OR until > sqlc.arg(now)::timestamptz);

-- name: Coupons :many
SELECT * FROM billing_coupons ORDER BY created_at DESC LIMIT 500;

-- name: GetCoupon :one
SELECT c.*, EXISTS (SELECT 1 FROM billing_coupon_uses u WHERE u.code = c.code AND u.user_id = $2) AS mine
FROM billing_coupons c WHERE c.code = $1;

-- name: LockCoupon :one
SELECT * FROM billing_coupons WHERE code = $1 FOR UPDATE;

-- name: AddCoupon :execrows
INSERT INTO billing_coupons (code, percent, months, plan, max_uses, note, valid_until, created_at, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) ON CONFLICT (code) DO NOTHING;

-- name: EndCoupon :execrows
UPDATE billing_coupons SET valid_until = sqlc.arg(at)::timestamptz WHERE code = $1 AND (valid_until IS NULL OR valid_until > sqlc.arg(at)::timestamptz);

-- name: UseCoupon :execrows
INSERT INTO billing_coupon_uses (code, user_id, used_at) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: CountCoupon :exec
UPDATE billing_coupons SET used = used + 1 WHERE code = $1;

-- name: GrantFree :execrows
INSERT INTO user_plans (user_id, per_month, until, updated_at, source) VALUES ($1, $2, $3, $4, 'coupon')
ON CONFLICT (user_id) DO UPDATE SET per_month = EXCLUDED.per_month, until = EXCLUDED.until, updated_at = EXCLUDED.updated_at,
  source = 'coupon', reason = '', given_by = ''
WHERE user_plans.until <= EXCLUDED.updated_at;

-- name: AddRefund :exec
-- One that happens only once for a payment keeps the row it has.
INSERT INTO billing_refunds (id, user_id, provider_id, payment, cents, reason, note, by_id, created_at, failed_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) ON CONFLICT DO NOTHING;

-- name: RefundOnce :one
SELECT * FROM billing_refunds WHERE payment = $1 AND reason = $2;

-- name: GetRefund :one
SELECT * FROM billing_refunds WHERE id = $1;

-- name: RefundTaken :exec
UPDATE billing_refunds SET provider_id = $2, failed_at = $3 WHERE id = $1;

-- name: RefundMailed :exec
UPDATE billing_refunds SET mailed_at = $2 WHERE id = $1;

-- name: UserRefunds :many
SELECT * FROM billing_refunds WHERE user_id = $1 ORDER BY created_at DESC;

-- name: RefundByProvider :one
SELECT * FROM billing_refunds WHERE provider_id = $1;

-- name: OpenRefunds :many
SELECT * FROM billing_refunds WHERE provider_id IS NULL AND failed_at IS NULL AND created_at < $1 ORDER BY created_at LIMIT 100;

-- name: Reminders :many
-- Open payments, and passes that end before a time.
SELECT s.*, c.customer_id FROM billing_subscriptions s JOIN billing_customers c ON c.user_id = s.user_id
WHERE (s.status = 'past_due' AND s.grace_until > sqlc.arg(now)::timestamptz AND s.reminded < 12)
  OR (s.status = 'active' AND s.days > 14 AND s.reminded = 0 AND s.period_end > sqlc.arg(now)::timestamptz AND s.period_end < sqlc.arg(soon)::timestamptz)
ORDER BY s.period_end LIMIT 500;

-- name: Reminded :exec
UPDATE billing_subscriptions SET reminded = $3 WHERE user_id = $1 AND subscription_id = $2;

-- name: AddArchive :exec
INSERT INTO billing_archive (id, mark, finder, sealed, created_at, ends_at) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (mark) DO UPDATE SET id = EXCLUDED.id, finder = EXCLUDED.finder, sealed = EXCLUDED.sealed, created_at = EXCLUDED.created_at, ends_at = EXCLUDED.ends_at;

-- name: Archived :many
SELECT * FROM billing_archive WHERE finder = $1 ORDER BY created_at DESC;

-- name: PurgeArchive :exec
DELETE FROM billing_archive WHERE ends_at < $1;
