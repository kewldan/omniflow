-- name: GetCustomer :one
SELECT * FROM users WHERE id = $1;

-- name: UpdateCustomerPreferences :one
UPDATE users
SET locale = sqlc.arg(locale), timezone = sqlc.arg(timezone), updated_at = now()
WHERE id = sqlc.arg(user_id) AND status <> 'deleted'
RETURNING *;

-- name: ApplyCustomerLifecycle :one
UPDATE users
SET status = sqlc.arg(status),
    suspended_at = sqlc.narg(suspended_at),
    deleted_at = sqlc.narg(deleted_at),
    anonymized_at = sqlc.narg(anonymized_at),
    retention_until = sqlc.narg(retention_until),
    updated_at = now()
WHERE id = sqlc.arg(user_id)
RETURNING *;

-- name: AnonymizeCustomerData :exec
WITH revoked_identities AS (
  UPDATE identities
  SET provider_subject = 'anonymized:' || id::text, status = 'revoked', revoked_at = now(), metadata = '{}'::jsonb
  WHERE identities.user_id = sqlc.arg(target_user_id)
), revoked_contacts AS (
  UPDATE contact_channels
  SET value_ciphertext = NULL, value_fingerprint = digest(id::text, 'sha256'), revoked_at = now(),
      transactional_enabled = false, marketing_enabled = false
  WHERE contact_channels.user_id = sqlc.arg(target_user_id)
), cleared_mapping AS (
  UPDATE remnawave_users SET telegram_id = NULL, observed_state = '{}'::jsonb WHERE remnawave_users.user_id = sqlc.arg(target_user_id)
), cleared_devices AS (
  -- Which devices the customer connected with is theirs, not evidence to keep.
  DELETE FROM device_sightings WHERE device_sightings.user_id = sqlc.arg(target_user_id)
), cleared_device_names AS (
  DELETE FROM device_aliases WHERE device_aliases.user_id = sqlc.arg(target_user_id)
), cleared_username AS (
  DELETE FROM telegram_usernames WHERE telegram_usernames.user_id = sqlc.arg(target_user_id)
), cleared_gift_addresses AS (
  -- The addresses this customer gave their gifts are other people's data.
  DELETE FROM gift_recipients
  WHERE gift_recipients.status = 'waiting'
    AND gift_recipients.gift_id IN (SELECT gifts.id FROM gifts WHERE gifts.sender_user_id = sqlc.arg(target_user_id))
), redacted_support AS (
  UPDATE support_messages SET body = '[anonymized]', telegram_message_id = NULL
  WHERE support_messages.ticket_id IN (SELECT support_tickets.id FROM support_tickets WHERE support_tickets.user_id = sqlc.arg(target_user_id))
), erased_history AS (
  -- The previous bot's rows about this customer are their data verbatim.
  DELETE FROM legacy_records WHERE legacy_records.user_id = sqlc.arg(target_user_id)
), erased_avatar AS (
  -- The stored Telegram photo, found by the Telegram ID the identity held
  -- before this statement rewrote it.
  DELETE FROM telegram_avatars
  WHERE telegram_avatars.telegram_id IN (
    SELECT identities.provider_subject::bigint FROM identities
    WHERE identities.user_id = sqlc.arg(target_user_id) AND identities.provider = 'telegram'
      AND identities.provider_subject ~ '^[0-9]{1,18}$'
  )
)
DELETE FROM referral_codes WHERE referral_codes.user_id = sqlc.arg(target_user_id);

-- name: ListCustomerIdentities :many
SELECT * FROM identities WHERE user_id = $1 ORDER BY created_at;

-- name: LinkCustomerIdentity :one
INSERT INTO identities (user_id, provider, provider_subject, verified_at, status, metadata)
VALUES (sqlc.arg(user_id), sqlc.arg(provider), sqlc.arg(provider_subject), sqlc.arg(verified_at), 'active', sqlc.arg(metadata))
ON CONFLICT (provider, provider_subject) DO UPDATE
SET verified_at = COALESCE(identities.verified_at, EXCLUDED.verified_at)
WHERE identities.user_id = EXCLUDED.user_id AND identities.status = 'active'
RETURNING *;

-- name: RevokeCustomerIdentity :one
UPDATE identities
SET status = 'revoked', revoked_at = now()
WHERE id = sqlc.arg(identity_id) AND user_id = sqlc.arg(user_id) AND status = 'active'
RETURNING *;

-- name: InsertConsentRecord :one
INSERT INTO consent_records (user_id, purpose, granted, policy_version, source, request_id)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: CreateContactChannel :one
INSERT INTO contact_channels (
  user_id, kind, value_ciphertext, value_fingerprint, verified_at,
  transactional_enabled, marketing_enabled
)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (kind, value_fingerprint) DO UPDATE
SET transactional_enabled = EXCLUDED.transactional_enabled,
    marketing_enabled = EXCLUDED.marketing_enabled
WHERE contact_channels.user_id = EXCLUDED.user_id AND contact_channels.revoked_at IS NULL
RETURNING *;

-- name: ListContactChannels :many
SELECT id, user_id, kind, value_fingerprint, verified_at, transactional_enabled,
       marketing_enabled, created_at, revoked_at
FROM contact_channels WHERE user_id = $1 AND revoked_at IS NULL ORDER BY created_at;

-- name: UpdateContactChannelPreferences :one
UPDATE contact_channels
SET transactional_enabled = sqlc.arg(transactional_enabled),
    marketing_enabled = sqlc.arg(marketing_enabled)
WHERE id = sqlc.arg(channel_id) AND user_id = sqlc.arg(user_id) AND revoked_at IS NULL
RETURNING *;

-- name: GetLatestConsents :many
SELECT DISTINCT ON (purpose) *
FROM consent_records
WHERE user_id = $1
ORDER BY purpose, occurred_at DESC;

-- name: InsertCustomerLifecycleEvent :one
INSERT INTO customer_lifecycle_events (user_id, action, reason, actor_type, actor_id, request_id)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: CreateCustomerImport :one
INSERT INTO customer_imports (source) VALUES ('remnawave') RETURNING *;

-- name: GetCustomerImport :one
SELECT * FROM customer_imports WHERE id = $1;

-- name: UpsertCustomerImportItem :one
INSERT INTO customer_import_items (import_id, source_id, status, fingerprint, staged_data, validation_errors)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (import_id, source_id) DO UPDATE
SET status = EXCLUDED.status,
    fingerprint = EXCLUDED.fingerprint,
    staged_data = EXCLUDED.staged_data,
    validation_errors = EXCLUDED.validation_errors
WHERE customer_import_items.status NOT IN ('applied', 'skipped')
RETURNING *;

-- name: ListCustomerImportItems :many
SELECT * FROM customer_import_items
WHERE import_id = $1 AND (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status))
ORDER BY source_id
LIMIT sqlc.arg(page_size);

-- name: ListCustomerImportTelegramIDs :many
SELECT source_id, (staged_data ->> 'telegramId')::bigint AS telegram_id
FROM customer_import_items
WHERE import_id = $1 AND staged_data ->> 'telegramId' IS NOT NULL;

-- name: GetCustomerImportItemCounts :one
SELECT count(*) FILTER (WHERE status = 'valid')::integer AS valid_count,
       count(*) FILTER (WHERE status = 'conflict')::integer AS conflict_count,
       count(*) FILTER (WHERE status = 'invalid')::integer AS invalid_count
FROM customer_import_items
WHERE import_id = $1;

-- name: ListTelegramIdentitySubjects :many
SELECT provider_subject
FROM identities
WHERE provider = 'telegram' AND status = 'active';

-- name: ListRemnawaveMappings :many
SELECT remnawave_id, telegram_id FROM remnawave_users;

-- name: ApplyCustomerImportItem :one
WITH locked_item AS (
  SELECT * FROM customer_import_items
  WHERE import_id = sqlc.arg(import_id) AND source_id = sqlc.arg(source_id) AND status = 'valid'
  FOR UPDATE
), created_user AS (
  INSERT INTO users (status, locale)
  SELECT 'active', sqlc.arg(locale) FROM locked_item
  RETURNING id
), mapping AS (
  INSERT INTO remnawave_users (user_id, remnawave_id, telegram_id, observed_state, reconciled_at)
  SELECT id, sqlc.arg(remnawave_id), sqlc.narg(telegram_id), sqlc.arg(observed_state), now()
  FROM created_user
  RETURNING user_id
)
UPDATE customer_import_items item
SET status = 'applied', user_id = mapping.user_id, applied_at = now()
FROM mapping
WHERE item.import_id = sqlc.arg(import_id) AND item.source_id = sqlc.arg(source_id)
RETURNING item.*;

-- name: UpdateCustomerImportProgress :one
UPDATE customer_imports
SET status = sqlc.arg(status), cursor = sqlc.narg(cursor), total_count = sqlc.arg(total_count),
    valid_count = sqlc.arg(valid_count), conflict_count = sqlc.arg(conflict_count),
    invalid_count = sqlc.arg(invalid_count), error_summary = sqlc.arg(error_summary), updated_at = now(),
    completed_at = CASE WHEN sqlc.arg(status) IN ('completed', 'failed', 'cancelled') THEN now() ELSE NULL END
WHERE id = sqlc.arg(import_id)
RETURNING *;

-- name: ListVisiblePlans :many
SELECT p.id, p.code, p.kind, p.sort_order, l.locale, l.name, l.description,
       v.id AS plan_version_id, v.version, v.billing_period, v.duration_seconds,
       v.traffic_allowance_bytes, v.device_limit, v.remnawave_squad_ids,
       v.recurring_capable, pr.currency, pr.amount_minor
FROM plans p
JOIN plan_localizations l ON l.plan_id = p.id AND l.locale = sqlc.arg(locale)
JOIN LATERAL (
  SELECT * FROM plan_versions pv
  WHERE pv.plan_id = p.id AND pv.retired_at IS NULL
  ORDER BY pv.version DESC LIMIT 1
) v ON true
JOIN plan_prices pr ON pr.plan_version_id = v.id
WHERE p.visible AND p.archived_at IS NULL
ORDER BY p.sort_order, p.code, pr.currency;

-- name: CreatePlan :one
INSERT INTO plans (code, kind, visible, sort_order) VALUES ($1, $2, $3, $4)
ON CONFLICT (code) DO UPDATE SET code = EXCLUDED.code
RETURNING *;

-- name: UpsertPlanLocalization :one
INSERT INTO plan_localizations (plan_id, locale, name, description)
VALUES ($1, $2, $3, $4)
ON CONFLICT (plan_id, locale) DO UPDATE SET name = EXCLUDED.name, description = EXCLUDED.description
RETURNING *;

-- name: NextPlanVersion :one
-- The parameter is typed explicitly in both places. Left as a bare $1 after
-- the ::text cast, PostgreSQL inferred it as text and the comparison with the
-- uuid column failed with "operator does not exist: uuid = text", which made
-- every new plan and plan version fail to save.
WITH locked AS (SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(plan_id)::uuid::text, 0)))
SELECT COALESCE(max(version), 0)::integer + 1 FROM plan_versions, locked WHERE plan_id = sqlc.arg(plan_id)::uuid;

-- name: CreatePlanVersion :one
INSERT INTO plan_versions (
  plan_id, version, billing_period, duration_seconds, traffic_allowance_bytes,
  device_limit, remnawave_squad_ids, upgrade_policy, downgrade_policy,
  cancellation_policy, recurring_capable, grace_period_seconds, trial_eligibility
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
RETURNING *;

-- name: CreatePlanPrice :one
INSERT INTO plan_prices (plan_version_id, currency, amount_minor)
VALUES ($1, $2, $3)
RETURNING *;

-- name: SetPlanVisibility :one
UPDATE plans SET visible = sqlc.arg(visible), sort_order = sqlc.arg(sort_order), highlighted = sqlc.arg(highlighted)
WHERE id = sqlc.arg(id) RETURNING *;

-- name: CreatePromotion :one
INSERT INTO promotions (
  code, kind, value, currency, starts_at, ends_at, redemption_limit,
  per_customer_limit, eligibility, active, credit_minor, tier_code, squad_id
)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10, sqlc.narg(credit_minor), sqlc.narg(tier_code), sqlc.narg(squad_id))
ON CONFLICT (code) DO UPDATE SET code = EXCLUDED.code
RETURNING *;

-- name: AddPromotionPlan :exec
INSERT INTO promotion_plans (promotion_id, plan_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: CreatePromoCode :one
INSERT INTO promo_codes (promotion_id, normalized_code, redemption_limit, active)
VALUES ($1,$2,$3,$4)
ON CONFLICT (normalized_code) DO UPDATE SET normalized_code = EXCLUDED.normalized_code
RETURNING *;

-- name: GetPlanVersionForOrder :one
SELECT p.code, p.kind, p.max_concurrent_per_customer, v.*, pr.currency, pr.amount_minor
FROM plan_versions v
JOIN plans p ON p.id = v.plan_id
JOIN plan_prices pr ON pr.plan_version_id = v.id
WHERE v.id = sqlc.arg(plan_version_id) AND pr.currency = sqlc.arg(currency);

-- name: GetPromoForRedemption :one
SELECT pc.*, p.kind, p.value, p.currency, p.starts_at, p.ends_at,
       p.redemption_limit AS promotion_redemption_limit, p.per_customer_limit, p.eligibility,
       p.applies_to, p.credit_minor, p.tier_code, p.squad_id AS squad_id
FROM promo_codes pc
JOIN promotions p ON p.id = pc.promotion_id
WHERE pc.normalized_code = sqlc.arg(normalized_code) AND pc.active AND p.active
FOR UPDATE OF pc, p;

-- name: CountPromoRedemptions :one
-- A redemption is written when the order is created, before any money moves,
-- so a redemption whose order closed unpaid — cancelled by the customer or
-- expired by the sweep — is a redemption that never happened and does not
-- count against any limit. A live pending order still counts: it is what
-- stops two parallel checkouts from both passing a limit of one.
SELECT count(*)::integer AS total_count,
       count(*) FILTER (WHERE r.user_id = sqlc.arg(user_id))::integer AS customer_count,
       count(*) FILTER (WHERE r.promo_code_id = sqlc.arg(promo_code_id))::integer AS code_count
FROM promo_redemptions r
JOIN orders o ON o.id = r.order_id
WHERE r.promotion_id = sqlc.arg(promotion_id)
  AND o.state NOT IN ('cancelled', 'expired');

-- name: CheckPromotionCustomerEligibility :one
-- A "new customer" is one who has never settled a subscription order. A
-- wallet top-up, a shop purchase, a gift bought for somebody else, or a code
-- a distributor paid for is not the purchase a welcome offer is about, so the
-- completed-order counts look at subscription operations only — the same
-- predicate referral qualification uses.
--
-- discountCooldownDays refuses a customer who had a discount in that many
-- days: a promo code that took money off an order that was paid (a personal
-- offer redeems through one too), or a discount the previous bot gave before
-- a migration. A reward that takes nothing off — days, credit, a trial — is
-- not a discount. Only settled orders count, so an abandoned checkout never
-- locks a customer out.
SELECT
  (NOT (sqlc.arg(eligibility)::jsonb ? 'locales') OR (sqlc.arg(eligibility)::jsonb -> 'locales') ? u.locale)
  AND (NOT COALESCE((sqlc.arg(eligibility)::jsonb ->> 'newCustomerOnly')::boolean, false)
       OR count(o.id) FILTER (WHERE o.state IN ('paid','fulfilled','partially_refunded','refunded')) = 0)
  AND count(o.id) FILTER (WHERE o.state IN ('paid','fulfilled','partially_refunded','refunded'))
       >= COALESCE((sqlc.arg(eligibility)::jsonb ->> 'minimumCompletedOrders')::integer, 0)
  AND (NOT (sqlc.arg(eligibility)::jsonb ? 'discountCooldownDays') OR (
    NOT EXISTS (
      SELECT 1 FROM promo_redemptions r
      JOIN orders discounted ON discounted.id = r.order_id
      WHERE r.user_id = u.id AND r.discount_minor > 0
        AND discounted.state IN ('paid','fulfilled','partially_refunded','refunded')
        AND r.redeemed_at > now() - make_interval(days => (sqlc.arg(eligibility)::jsonb ->> 'discountCooldownDays')::int))
    AND NOT EXISTS (
      SELECT 1 FROM legacy_customer_discounts ld
      WHERE ld.user_id = u.id
        AND ld.last_discount_at > now() - make_interval(days => (sqlc.arg(eligibility)::jsonb ->> 'discountCooldownDays')::int))
  )) AS eligible
FROM users u
LEFT JOIN orders o ON o.user_id = u.id
  AND o.operation IN ('purchase','extension','renewal','upgrade','downgrade')
WHERE u.id = sqlc.arg(user_id)
GROUP BY u.id;

-- name: IsPromotionPlanEligible :one
-- A promotion must name the plans catalogue to discount a plan.
--
-- The applies_to clause is load-bearing rather than belt-and-braces: an
-- unscoped promotion has no promotion_plans rows, so without it a promotion
-- written for the shop would pass the wildcard branch and discount every plan.
SELECT (
  EXISTS (
    SELECT 1 FROM promotions p
    WHERE p.id = sqlc.arg(target_promotion_id) AND p.applies_to = 'plans'
  )
  AND (
    NOT EXISTS (SELECT 1 FROM promotion_plans pp WHERE pp.promotion_id = sqlc.arg(target_promotion_id))
    OR EXISTS (
      SELECT 1 FROM promotion_plans pp
      WHERE pp.promotion_id = sqlc.arg(target_promotion_id) AND pp.plan_id = sqlc.arg(target_plan_id)
    )
  )
)::boolean AS eligible;

-- name: IsPromotionGoodsEligible :one
-- The same rule for the shop. Empty scoping means every visible product,
-- which is safe here in a way the applies_to default was not: an operator
-- writing a goods promotion has by definition decided goods are in scope.
SELECT (
  EXISTS (
    SELECT 1 FROM promotions p
    WHERE p.id = sqlc.arg(target_promotion_id) AND p.applies_to = 'goods'
  )
  AND (
    NOT EXISTS (SELECT 1 FROM promotion_goods pg WHERE pg.promotion_id = sqlc.arg(target_promotion_id))
    OR EXISTS (
      SELECT 1 FROM promotion_goods pg
      WHERE pg.promotion_id = sqlc.arg(target_promotion_id) AND pg.product_id = sqlc.arg(target_product_id)
    )
  )
)::boolean AS eligible;

-- name: InsertPromoRedemption :one
INSERT INTO promo_redemptions (promo_code_id, promotion_id, user_id, order_id, discount_minor)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: CreateOrder :one
-- An order the wallet covers in full is born paid, and it is paid by the
-- wallet amount at the instant it is created. Writing paid_minor and paid_at
-- here rather than leaving them for the worker's `fulfilled` transition is
-- what lets reporting place the sale in the period it happened and lets
-- referral qualification read the settled amount inside the same transaction.
INSERT INTO orders (
  user_id, state, operation, currency, subtotal_minor, discount_minor,
  wallet_minor, external_minor, idempotency_key, expires_at,
  subscription_id, selected_squad_ids, paid_minor, paid_at,
  loyalty_discount_minor, loyalty_tier_code
)
VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12,
  CASE WHEN $2::text = 'paid' THEN $7::bigint ELSE 0 END,
  CASE WHEN $2::text = 'paid' THEN now() ELSE NULL END,
  $13, $14
)
ON CONFLICT (user_id, idempotency_key) DO UPDATE SET idempotency_key = EXCLUDED.idempotency_key
RETURNING *;

-- name: GetOrder :one
SELECT * FROM orders WHERE id = $1;

-- name: GetOrderByIdempotency :one
SELECT * FROM orders WHERE user_id = $1 AND idempotency_key = $2;

-- name: CountClosedOrdersForKey :one
-- How many orders a repeatable key has already opened that closed unpaid. A
-- key may carry a caller's prefix ("bot-reset:…") and the ":again:N" suffix a
-- later attempt was given, so both are set aside before the comparison. A paid
-- order is not counted: the same key must keep reaching it.
SELECT count(*)::integer
FROM orders
WHERE user_id = sqlc.arg(user_id)
  AND state IN ('cancelled', 'expired')
  AND right(regexp_replace(idempotency_key, ':again:[0-9]+$', ''), char_length(sqlc.arg(key)::text)) = sqlc.arg(key)::text;

-- name: GetOrderEntitlementSpec :one
SELECT ol.plan_version_id, pv.duration_seconds, pv.traffic_allowance_bytes,
       pv.device_limit, pv.remnawave_squad_ids, pv.upgrade_policy,
       pv.downgrade_policy, pv.cancellation_policy, ol.plan_id, p.kind AS plan_kind
FROM order_lines ol
JOIN plan_versions pv ON pv.id = ol.plan_version_id
JOIN plans p ON p.id = ol.plan_id
WHERE ol.order_id = $1;

-- name: LockOrderPromoLimits :one
-- The limits of the promotion an order redeemed, with the promotion and code
-- rows locked the way a checkout locks them, so a late settlement re-checking
-- the limits and a new checkout claiming them cannot both pass a limit of one.
SELECT r.promo_code_id, r.promotion_id,
       pc.redemption_limit AS code_limit,
       p.redemption_limit AS promotion_limit,
       p.per_customer_limit
FROM promo_redemptions r
JOIN promo_codes pc ON pc.id = r.promo_code_id
JOIN promotions p ON p.id = r.promotion_id
WHERE r.order_id = $1
FOR UPDATE OF pc, p;

-- name: ClaimTrial :execrows
-- Claims the customer's one trial for an order.
--
-- A claim whose order closed unpaid is a claim that never happened, so it is
-- taken over rather than refused; a claim behind a live or paid order stands,
-- and no row is affected. An order re-claiming its own trial — a late payment
-- settling the order that made the claim — always succeeds.
INSERT INTO trial_claims (user_id, plan_id, order_id)
VALUES (sqlc.arg(user_id), sqlc.arg(plan_id), sqlc.arg(order_id))
ON CONFLICT (user_id) DO UPDATE
SET plan_id = EXCLUDED.plan_id, order_id = EXCLUDED.order_id, origin = 'omniflow', claimed_at = now()
WHERE trial_claims.order_id = EXCLUDED.order_id
   OR EXISTS (SELECT 1 FROM orders closed
     WHERE closed.id = trial_claims.order_id AND closed.state IN ('cancelled', 'expired'));

-- name: LockTrialClaim :many
-- The customer's trial claim and the state of the order behind it, locked so
-- a decision made on it holds until the transaction ends. ClaimTrial's rule
-- reads the same two facts. A claim carried over from the previous bot has no
-- order and no state, and stands like a claim behind a paid order.
SELECT tc.order_id, claimed.state AS order_state
FROM trial_claims tc
LEFT JOIN orders claimed ON claimed.id = tc.order_id
WHERE tc.user_id = $1
FOR UPDATE OF tc;

-- name: GetPlanVersionGracePeriod :one
-- The grace window the fulfillment worker adds to the paid end when it pushes
-- an expiry to Remnawave. It is read per operation rather than copied into the
-- desired state, so every creator of an operation agrees on it by construction.
SELECT grace_period_seconds FROM plan_versions WHERE id = $1;

-- name: GetLatestEntitlementForChange :one
-- The entitlement a change to the subscription builds on and supersedes.
--
-- A paused entitlement is included: it is the subscription's live entitlement
-- with its clock stopped, and a change that ignored it would open a second
-- live entitlement beside it and let a later resume hand the paused days out
-- again. The caller measures the paused remainder from now rather than
-- reading ends_at, which is frozen at the pause instant.
SELECT * FROM entitlements
WHERE user_id = sqlc.arg(user_id)
  AND (sqlc.narg(subscription_id)::uuid IS NULL OR subscription_id = sqlc.narg(subscription_id)::uuid)
  AND status IN ('pending', 'active', 'limited', 'disabled', 'paused')
ORDER BY ends_at DESC
LIMIT 1
FOR UPDATE;

-- name: LockOrder :one
SELECT * FROM orders WHERE id = $1 FOR UPDATE;

-- name: InsertOrderLine :one
INSERT INTO order_lines (order_id, plan_id, plan_version_id, unit_amount_minor, snapshot)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (order_id, plan_version_id) DO UPDATE SET snapshot = order_lines.snapshot
RETURNING *;

-- name: UpdateOrderPayment :one
-- paid_at is set the first time the order settles and never again. COALESCE is
-- what makes that true: a partial refund moves the state through this statement
-- a second time, and a sale must not change reporting period because somebody
-- was refunded a month later.
UPDATE orders
SET state = sqlc.arg(state), paid_minor = sqlc.arg(paid_minor),
    paid_at = CASE
      WHEN sqlc.arg(state) IN ('paid', 'fulfilled', 'partially_refunded', 'refunded')
      THEN COALESCE(paid_at, now())
      ELSE paid_at
    END,
    updated_at = now()
WHERE id = sqlc.arg(order_id)
RETURNING *;

-- name: UpdateOrderRefund :one
UPDATE orders
SET state = sqlc.arg(state), refunded_minor = sqlc.arg(refunded_minor), updated_at = now()
WHERE id = sqlc.arg(order_id)
RETURNING *;

-- name: MarkOrderFulfilled :execrows
-- Moves a paid order to fulfilled, and nothing else.
--
-- The state guard is the point. Provisioning is asynchronous, and a refund
-- can land between settlement and the worker's success: an unguarded write
-- turned a refunded order back into a fulfilled one, and the refund vanished
-- from the order's state. A partially refunded order stays partially
-- refunded for the same reason. paid_at follows the same first-settlement
-- rule as UpdateOrderPayment; for a paid order it is already set.
UPDATE orders
SET state = 'fulfilled', paid_at = COALESCE(paid_at, now()), updated_at = now()
WHERE id = $1 AND state = 'paid';

-- name: RetireUnprovisionedEntitlement :execrows
-- Retires an entitlement that was never provisioned and never will be: its
-- order was refunded before the first push reached Remnawave, or it was
-- scheduled to start later and the change it carried was given back. It is
-- `superseded` rather than deleted, so the order still explains itself.
UPDATE entitlements
SET status = 'superseded', updated_at = now()
WHERE id = $1 AND status = 'pending';

-- name: ExtendOrderExpiry :one
-- Lengthens a pending order's payment window for a provider chosen after the
-- order was created. GREATEST keeps it from ever shortening one, the state
-- guard keeps a closed order closed, and a goods order is excluded because its
-- deadline is the gateway quote's validity rather than a payment window.
UPDATE orders
SET expires_at = GREATEST(expires_at, sqlc.arg(expires_at)::timestamptz), updated_at = now()
WHERE id = sqlc.arg(order_id) AND state = 'pending' AND operation <> 'goods'
RETURNING *;

-- name: CancelOrder :one
WITH mutation AS (
  INSERT INTO order_mutations (order_id, action, idempotency_key, reason)
  VALUES (sqlc.arg(order_id), 'cancel', sqlc.arg(idempotency_key), sqlc.arg(reason))
  ON CONFLICT (order_id, action, idempotency_key) DO UPDATE SET idempotency_key = EXCLUDED.idempotency_key
)
UPDATE orders SET state = 'cancelled', updated_at = now()
WHERE orders.id = sqlc.arg(order_id) AND orders.state IN ('draft', 'pending', 'cancelled')
RETURNING orders.*;

-- name: ExpirePendingOrders :many
WITH expired AS (
  SELECT id FROM orders WHERE state IN ('draft','pending') AND expires_at <= now() FOR UPDATE SKIP LOCKED
), mutations AS (
  INSERT INTO order_mutations (order_id, action, idempotency_key, reason)
  SELECT id, 'expire', 'system:expiry', 'payment window elapsed' FROM expired
  ON CONFLICT DO NOTHING
)
UPDATE orders SET state = 'expired', updated_at = now() WHERE id IN (SELECT id FROM expired)
RETURNING *;

-- name: CreatePaymentIntent :one
INSERT INTO payment_intents (
  order_id, provider, status, amount_minor, currency, provider_reference,
  checkout_url, idempotency_key, capabilities, receipt_metadata, save_method_consent_at, method
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, sqlc.narg(save_method_consent_at), sqlc.arg(method))
ON CONFLICT (provider, idempotency_key) DO UPDATE SET idempotency_key = EXCLUDED.idempotency_key
RETURNING *;

-- name: GetPaymentIntent :one
SELECT * FROM payment_intents WHERE id = $1;

-- name: GetPaymentIntentByIdempotency :one
SELECT * FROM payment_intents WHERE provider = $1 AND idempotency_key = $2;

-- name: AcquirePaymentMutationLock :exec
SELECT pg_advisory_lock(hashtextextended($1, 0));

-- name: ReleasePaymentMutationLock :exec
SELECT pg_advisory_unlock(hashtextextended($1, 0));

-- name: GetPaymentIntentByProviderReference :one
SELECT * FROM payment_intents WHERE provider = $1 AND provider_reference = $2;

-- name: GetPaymentIntentByOrderProvider :one
SELECT * FROM payment_intents WHERE order_id = $1 AND provider = $2 ORDER BY created_at DESC LIMIT 1;

-- name: GetOpenPaymentIntentByPayerTelegram :one
-- For providers whose notification names the payer rather than the order
-- (Tribute donations): the newest open intent of that provider, for exactly
-- that amount, on a pending order of the customer holding that Telegram ID.
SELECT pi.*
FROM payment_intents pi
JOIN orders o ON o.id = pi.order_id
JOIN identities i ON i.user_id = o.user_id AND i.provider = 'telegram' AND i.status = 'active'
WHERE pi.provider = sqlc.arg(provider)
  AND i.provider_subject = sqlc.arg(telegram_subject)::text
  AND pi.amount_minor = sqlc.arg(amount_minor)
  AND pi.currency = sqlc.arg(currency)
  AND pi.status IN ('pending', 'requires_action', 'processing')
  AND o.state = 'pending'
ORDER BY pi.created_at DESC
LIMIT 1;

-- name: ListPaymentIntentsForReconciliation :many
-- Intents the provider may have settled without Omniflow hearing about it.
--
-- A `succeeded` intent on an order that is still `pending` is included on
-- purpose: it is a charge that was recorded without being settled, and polling
-- it again routes it through settlement. The order predicate is what keeps a
-- legitimately settled intent out of the batch once its order has moved on.
SELECT pi.* FROM payment_intents pi
WHERE pi.provider = ANY(sqlc.arg(providers)::text[])
  AND pi.created_at > now() - interval '30 days'
  AND pi.provider_reference IS NOT NULL AND pi.updated_at < now() - interval '1 minute'
  AND (
    pi.status IN ('pending','processing')
    OR (pi.status = 'succeeded' AND EXISTS (
      SELECT 1 FROM orders o WHERE o.id = pi.order_id AND o.state = 'pending'
    ))
  )
ORDER BY pi.updated_at
LIMIT sqlc.arg(page_size);

-- name: UpdatePaymentIntentStatus :one
UPDATE payment_intents
SET status = sqlc.arg(status), provider_reference = COALESCE(sqlc.narg(provider_reference), provider_reference),
    checkout_url = COALESCE(sqlc.narg(checkout_url), checkout_url), updated_at = now()
WHERE id = sqlc.arg(payment_intent_id)
RETURNING *;

-- name: InsertPaymentEvent :one
INSERT INTO payment_events (
  payment_intent_id, type, previous_status, status, amount_minor, currency,
  provider_event_id, details
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (payment_intent_id, provider_event_id, type) DO UPDATE SET details = payment_events.details
RETURNING *;

-- name: InsertWebhookEvent :one
INSERT INTO provider_webhook_events (
  provider, provider_event_id, signature_valid, body_sha256, raw_body, headers
)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (provider, provider_event_id) DO UPDATE SET provider_event_id = EXCLUDED.provider_event_id
RETURNING *;

-- name: CompleteWebhookEvent :one
UPDATE provider_webhook_events
SET status = sqlc.arg(status), error_code = sqlc.narg(error_code), processed_at = now()
WHERE id = sqlc.arg(webhook_event_id)
RETURNING *;

-- name: CreateRefund :one
INSERT INTO refunds (payment_intent_id, status, amount_minor, currency, provider_reference, reason, idempotency_key, receipt_metadata)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (payment_intent_id, idempotency_key) DO UPDATE SET idempotency_key = EXCLUDED.idempotency_key
RETURNING *;

-- name: GetRefund :one
SELECT * FROM refunds WHERE id = $1;

-- name: RecordRefundOutcome :one
-- Writes what the provider answered onto a refund recorded before it was
-- asked. Only a refund still waiting on that answer moves, so a revival that
-- races the original request cannot overwrite an outcome already recorded.
UPDATE refunds
SET status = sqlc.arg(status),
    provider_reference = COALESCE(sqlc.narg(provider_reference), provider_reference),
    updated_at = now()
WHERE id = sqlc.arg(refund_id) AND status = 'pending' AND provider_reference IS NULL
RETURNING *;

-- name: ListUnansweredRefunds :many
-- Refunds recorded before the provider was asked whose answer was never
-- written: the process stopped between the two, or the provider could not be
-- reached. Asking again with the same idempotency key is safe. A day is the
-- horizon, because that is how long a provider holds an idempotency key; an
-- older one is left to the operator it was reported to.
SELECT * FROM refunds
WHERE status = 'pending' AND provider_reference IS NULL
  AND created_at < now() - interval '1 minute'
  AND created_at > now() - interval '24 hours'
ORDER BY created_at
LIMIT $1;

-- name: ListPendingRefundsForIntent :many
-- Refunds of one payment still waiting to be confirmed, oldest first.
SELECT * FROM refunds
WHERE payment_intent_id = $1 AND status = 'pending'
ORDER BY created_at, id;

-- name: SettlePendingRefund :one
-- Writes the final status of a refund the provider had accepted without
-- confirming. A refund that already has one is left alone; a status that is
-- still `pending` only marks when the provider was last asked.
UPDATE refunds
SET status = sqlc.arg(status),
    provider_reference = COALESCE(provider_reference, sqlc.narg(provider_reference)),
    updated_at = now()
WHERE id = sqlc.arg(refund_id) AND status = 'pending'
RETURNING *;

-- name: ListUnconfirmedRefunds :many
-- Refunds a provider accepted and named but had not completed when it
-- answered. Each is asked about every ten minutes for thirty days.
SELECT r.* FROM refunds r
JOIN payment_intents i ON i.id = r.payment_intent_id
WHERE r.status = 'pending' AND r.provider_reference IS NOT NULL
  AND i.provider = ANY (sqlc.arg(providers)::text[])
  AND r.updated_at < now() - interval '10 minutes'
  AND r.created_at > now() - interval '30 days'
ORDER BY r.updated_at
LIMIT sqlc.arg(page_size);

-- name: ListUnpostedRefunds :many
-- Succeeded refunds with no ledger movement: the process stopped, or the
-- posting failed, between writing the refund and taking back what it bought.
SELECT r.* FROM refunds r
WHERE r.status = 'succeeded' AND r.updated_at < now() - interval '1 minute'
  AND NOT EXISTS (
    SELECT 1 FROM ledger_transactions t
    WHERE t.reference_type = 'refund' AND t.reference_id = r.id::text AND t.type = 'refund'
  )
ORDER BY r.created_at
LIMIT $1;

-- name: ListUnpostedRefundsForIntent :many
SELECT r.* FROM refunds r
WHERE r.payment_intent_id = $1 AND r.status = 'succeeded'
  AND NOT EXISTS (
    SELECT 1 FROM ledger_transactions t
    WHERE t.reference_type = 'refund' AND t.reference_id = r.id::text AND t.type = 'refund'
  )
ORDER BY r.created_at, r.id;

-- name: GetSucceededRefundAmount :one
SELECT COALESCE(sum(amount_minor), 0)::bigint AS amount_minor
FROM refunds
WHERE payment_intent_id = $1 AND status = 'succeeded';

-- name: GetRefundByIdempotency :one
SELECT * FROM refunds WHERE payment_intent_id = $1 AND idempotency_key = $2;

-- name: GetReservedRefundAmount :one
SELECT COALESCE(sum(amount_minor), 0)::bigint AS amount_minor
FROM refunds
WHERE payment_intent_id = $1 AND status IN ('pending', 'processing', 'succeeded');

-- name: ApproveManualPayment :one
INSERT INTO manual_payment_approvals (payment_intent_id, decision, operator_id, reason, idempotency_key, request_id)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (payment_intent_id) DO UPDATE SET payment_intent_id = EXCLUDED.payment_intent_id
RETURNING *;

-- name: CreateLedgerTransaction :one
INSERT INTO ledger_transactions (type, reference_type, reference_id, idempotency_key, reason, actor_id)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (idempotency_key) DO UPDATE SET idempotency_key = EXCLUDED.idempotency_key
RETURNING *;

-- name: GetLedgerTransactionByIdempotency :one
SELECT * FROM ledger_transactions WHERE idempotency_key = $1;

-- name: InsertLedgerEntry :one
INSERT INTO ledger_entries (transaction_id, account_type, user_id, currency, amount_minor, expires_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (transaction_id, account_type, user_id, currency) DO UPDATE SET amount_minor = ledger_entries.amount_minor
RETURNING *;

-- name: ListLedgerEntriesByTransaction :many
SELECT * FROM ledger_entries WHERE transaction_id = $1 ORDER BY account_type, user_id NULLS LAST;

-- name: GetWalletBalance :one
SELECT COALESCE(sum(amount_minor), 0)::bigint AS balance_minor
FROM ledger_entries
WHERE account_type = 'customer_wallet' AND user_id = $1 AND currency = $2
;

-- name: GetWalletBalances :many
-- The one definition of what a customer's wallet holds and may spend, per
-- currency. total_minor is the ledger; reserved_minor is what the customer's
-- draft and pending orders have already claimed; available_minor is what a new
-- order may spend, never below zero. Order creation, the shop, a top-up
-- refund, and the customer's wallet screen all read it here, so "available"
-- cannot come to mean two things. A null currency lists every currency the
-- ledger holds; a currency the ledger has never seen has no row and reads as
-- zero.
WITH ledger AS (
  SELECT wallet_entry.currency, sum(wallet_entry.amount_minor)::bigint AS total_minor
  FROM ledger_entries wallet_entry
  WHERE wallet_entry.account_type = 'customer_wallet' AND wallet_entry.user_id = sqlc.arg(user_id)
    AND (sqlc.narg(currency)::text IS NULL OR wallet_entry.currency = sqlc.narg(currency)::text)
  GROUP BY wallet_entry.currency
), reserved AS (
  -- A change order's credit line arrives in the wallet when it settles and is
  -- spent by the same order, so only the wallet part beyond it is reserved.
  SELECT reserved_order.currency,
         sum(GREATEST(reserved_order.wallet_minor - COALESCE(reserved_credit.credit_minor, 0), 0))::bigint AS reserved_minor
  FROM orders reserved_order
  LEFT JOIN order_credits reserved_credit
    ON reserved_credit.order_id = reserved_order.id AND reserved_credit.credited_at IS NULL
  WHERE reserved_order.user_id = sqlc.arg(user_id) AND reserved_order.state IN ('draft', 'pending')
    AND (sqlc.narg(currency)::text IS NULL OR reserved_order.currency = sqlc.narg(currency)::text)
  GROUP BY reserved_order.currency
)
SELECT ledger.currency, ledger.total_minor,
       COALESCE(reserved.reserved_minor, 0)::bigint AS reserved_minor,
       GREATEST(ledger.total_minor - COALESCE(reserved.reserved_minor, 0), 0)::bigint AS available_minor
FROM ledger
LEFT JOIN reserved ON reserved.currency = ledger.currency
ORDER BY ledger.currency;

-- name: ListExpiredWalletCredits :many
SELECT e.*,
  GREATEST(
    LEAST(
      e.amount_minor,
      (SELECT COALESCE(sum(balance_entry.amount_minor), 0)
       FROM ledger_entries balance_entry
       WHERE balance_entry.account_type = 'customer_wallet'
         AND balance_entry.user_id = e.user_id
         AND balance_entry.currency = e.currency)
      - (SELECT COALESCE(sum(later_credit.amount_minor), 0)
         FROM ledger_entries later_credit
         WHERE later_credit.account_type = 'customer_wallet'
           AND later_credit.user_id = e.user_id
           AND later_credit.currency = e.currency
           AND later_credit.amount_minor > 0
           AND (later_credit.created_at, later_credit.id) > (e.created_at, e.id))
    ),
    0
  )::bigint AS amount_to_expire
FROM ledger_entries e
WHERE e.account_type = 'customer_wallet' AND e.amount_minor > 0 AND e.expires_at <= now()
  AND NOT EXISTS (
    SELECT 1 FROM ledger_transactions t
    WHERE t.type = 'expiration' AND t.reference_type = 'ledger_entry' AND t.reference_id = e.id::text
  )
ORDER BY e.created_at, e.id
LIMIT $1;

-- name: CreateEntitlement :one
INSERT INTO entitlements (
  user_id, order_id, plan_version_id, starts_at, ends_at,
  traffic_allowance_bytes, device_limit, remnawave_squad_ids, subscription_id
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (order_id) DO UPDATE SET order_id = EXCLUDED.order_id
RETURNING *;

-- name: GetEntitlement :one
SELECT * FROM entitlements WHERE id = $1;

-- name: LockEntitlementByOrder :one
SELECT * FROM entitlements WHERE order_id = $1 FOR UPDATE;

-- name: ShortenEntitlement :one
-- Moves an entitlement's end earlier, for a refund that takes back the period
-- its order bought. LEAST keeps it from ever lengthening one.
UPDATE entitlements
SET ends_at = LEAST(ends_at, sqlc.arg(ends_at)::timestamptz), updated_at = now()
WHERE id = sqlc.arg(entitlement_id)
RETURNING *;

-- name: ListEntitlementsForReconciliation :many
-- An entitlement that ended before the horizon is history rather than state:
-- Remnawave expired the user on its own, and the only thing a reconcile could
-- still do is re-push an expiry that has passed or recreate a user an operator
-- deleted on purpose. The horizon is chosen by the scheduler, not here.
SELECT * FROM entitlements
WHERE status IN ('active', 'limited', 'disabled', 'expired')
  AND ends_at >= sqlc.arg(ended_after)::timestamptz
  AND (reconciled_at IS NULL OR reconciled_at < now() - interval '15 minutes')
ORDER BY reconciled_at NULLS FIRST
LIMIT sqlc.arg(page_size);

-- name: GetRemnawaveMappingByCustomer :one
SELECT * FROM remnawave_users WHERE user_id = $1;

-- name: UpsertRemnawaveMapping :one
INSERT INTO remnawave_users (user_id, remnawave_id, observed_state, reconciled_at)
VALUES ($1, $2, $3, now())
ON CONFLICT (user_id) DO UPDATE
SET remnawave_id = EXCLUDED.remnawave_id,
    observed_state = EXCLUDED.observed_state,
    reconciled_at = now()
RETURNING *;

-- name: CreateFulfillmentOperation :one
INSERT INTO fulfillment_operations (
  entitlement_id, operation, idempotency_key, correlation_id, desired_state
)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (idempotency_key) DO UPDATE SET idempotency_key = EXCLUDED.idempotency_key
RETURNING *;

-- name: LockFulfillmentOperation :one
SELECT * FROM fulfillment_operations WHERE id = $1 FOR UPDATE;

-- name: ListStalledFulfillmentOperations :many
-- Operations that should have run by now and have not: a settlement whose
-- process could not insert the job, or a job the queue discarded after its
-- last attempt. The worker re-inserts the job for each; River's uniqueness on
-- the operation ID makes that a no-op when the job is merely queued.
--
-- A `running` operation is included once its claim lease is long past: for a
-- running row next_attempt_at is the lease expiry, and a run that has not
-- recorded by then died between claiming the operation and writing the result.
-- The worker takes an expired claim over rather than waiting on it.
SELECT * FROM fulfillment_operations
WHERE status IN ('pending', 'retrying', 'running')
  AND next_attempt_at < sqlc.arg(before)::timestamptz
  AND created_at < sqlc.arg(before)::timestamptz
ORDER BY next_attempt_at
LIMIT sqlc.arg(page_size);

-- name: UpdateFulfillmentOperation :one
UPDATE fulfillment_operations
SET status = sqlc.arg(status), attempt_count = sqlc.arg(attempt_count),
    next_attempt_at = sqlc.arg(next_attempt_at), last_error_code = sqlc.narg(last_error_code),
    updated_at = now(), completed_at = CASE WHEN sqlc.arg(status) IN ('succeeded', 'failed', 'cancelled') THEN now() ELSE NULL END
WHERE id = sqlc.arg(operation_id)
RETURNING *;

-- name: DeleteFulfillmentHistoryForOperation :exec
DELETE FROM fulfillment_history WHERE operation_id = $1;

-- name: DeleteQuietReconcile :execrows
-- Drops a reconcile that found Remnawave already as desired: nothing was
-- corrected, so the row would record only that a timer fired. Its history,
-- which a first-attempt reconcile does not have, is deleted first.
DELETE FROM fulfillment_operations WHERE id = $1 AND operation = 'reconcile';

-- name: InsertFulfillmentHistory :one
INSERT INTO fulfillment_history (
  operation_id, status, correlation_id, request_summary, response_summary, error_code
)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: UpdateEntitlementObservedState :one
-- The reconciler's write, aware that a paused entitlement is a disabled user.
--
-- `paused_at` is cleared whenever the incoming status is not `paused`, which is
-- what keeps the table's pairing constraint satisfiable. It matters more than it
-- looks: without it, a reconcile that saw a disabled Remnawave user would drop
-- the entitlement out of `paused` and leave the pause instant behind, and the
-- customer would silently lose the days they were owed. With the constraint, the
-- write would simply fail — which is why the clearing belongs here rather than
-- in a caller that could forget.
UPDATE entitlements
SET status = sqlc.arg(status), remnawave_user_id = COALESCE(sqlc.narg(remnawave_user_id), remnawave_user_id),
    observed_state = sqlc.arg(observed_state),
    paused_at = CASE WHEN sqlc.arg(status) = 'paused' THEN paused_at ELSE NULL END,
    reconciled_at = now(), updated_at = now()
WHERE id = sqlc.arg(entitlement_id)
RETURNING *;

-- name: SupersedePreviousEntitlements :exec
-- Superseding is scoped to one subscription so buying a second subscription
-- never retires the first one's entitlement.
--
-- A paused entitlement is retired too, and its pause is closed in the same
-- write: the instant is cleared, because the table refuses `superseded` next
-- to a pause instant, and the elapsed pause is added to paused_seconds so the
-- row still explains itself. The time the pause was preserving is not lost —
-- the entitlement replacing this one was built on it.
UPDATE entitlements
SET status = 'superseded',
    paused_seconds = paused_seconds + CASE
      WHEN paused_at IS NOT NULL THEN GREATEST(0, extract(epoch FROM (now() - paused_at))::bigint)
      ELSE 0
    END,
    paused_at = NULL,
    updated_at = now()
WHERE user_id = sqlc.arg(user_id)
  AND id <> sqlc.arg(current_entitlement_id)
  AND subscription_id IS NOT DISTINCT FROM sqlc.narg(subscription_id)::uuid
  AND status IN ('pending', 'active', 'limited', 'disabled', 'paused');

-- name: InsertEntitlementDrift :one
INSERT INTO entitlement_drifts (entitlement_id, kind, expected, observed)
VALUES ($1, $2, $3, $4)
ON CONFLICT (entitlement_id, kind) WHERE status = 'open'
DO UPDATE SET expected = EXCLUDED.expected, observed = EXCLUDED.observed, detected_at = now()
RETURNING *;

-- name: ResolveEntitlementDrifts :exec
UPDATE entitlement_drifts
SET status = 'resolved', resolved_at = now()
WHERE entitlement_id = $1 AND status = 'open';

-- name: ListOpenEntitlementDrifts :many
SELECT * FROM entitlement_drifts WHERE status = 'open' ORDER BY detected_at DESC LIMIT $1;

-- name: InsertAuditEvent :one
-- The single writer for the audit trail. `category` and `outcome` are the two
-- axes the admin panel filters and exports on, so every caller classifies its
-- event rather than letting it fall into an untyped bucket.
INSERT INTO audit_events (
  actor_type, actor_id, action, category, outcome,
  target_type, target_id, reason, request_id, metadata
) VALUES (
  sqlc.arg(actor_type), sqlc.narg(actor_id), sqlc.arg(action),
  sqlc.arg(category), sqlc.arg(outcome),
  sqlc.arg(target_type), sqlc.arg(target_id),
  sqlc.narg(reason), sqlc.narg(request_id), sqlc.arg(metadata)
)
RETURNING *;

-- name: PauseEntitlement :one
-- Freezes an entitlement's remaining time.
--
-- The guard is in the predicate rather than in Go: only an active or limited
-- entitlement can be paused, so two operators pressing pause at the same moment
-- produce one pause and one "no rows", instead of a second pause that resets
-- the instant the first one recorded and loses the days between them.
UPDATE entitlements
SET status = 'paused', paused_at = now(), updated_at = now()
WHERE id = sqlc.arg(entitlement_id)
  AND status IN ('active', 'limited')
  AND paused_at IS NULL
RETURNING *;

-- name: ResumeEntitlement :one
-- Gives back exactly the time the pause took.
--
-- `ends_at` moves by the elapsed pause and `paused_seconds` records the same
-- amount, so the two together are a checkable statement: an entitlement whose
-- expiry sits later than its order paid for is explained by its own column.
UPDATE entitlements
SET status = 'active',
    ends_at = ends_at + (now() - paused_at),
    paused_seconds = paused_seconds + GREATEST(0, extract(epoch FROM (now() - paused_at))::bigint),
    paused_at = NULL,
    updated_at = now()
WHERE id = sqlc.arg(entitlement_id)
  AND status = 'paused'
  AND paused_at IS NOT NULL
RETURNING *;

-- name: GetLatestEntitlementAnyStatus :one
-- The customer's most recent entitlement of any status: the plan a "days"
-- promo code extends, even when the subscription has already lapsed.
SELECT * FROM entitlements WHERE user_id = sqlc.arg(user_id) ORDER BY ends_at DESC LIMIT 1;

-- name: GetPlanVersionCurrency :one
-- Any currency the version is priced in, to read it through GetPlanVersionForOrder.
SELECT currency FROM plan_prices WHERE plan_version_id = sqlc.arg(plan_version_id) ORDER BY currency LIMIT 1;

-- name: GetTrialPlanVersionForReward :one
-- The newest version of a live trial plan, which a "trial" promo code grants.
SELECT v.id, pr.currency
FROM plans p
JOIN plan_versions v ON v.plan_id = p.id
JOIN plan_prices pr ON pr.plan_version_id = v.id
WHERE p.kind = 'trial' AND p.archived_at IS NULL AND v.retired_at IS NULL
ORDER BY p.visible DESC, v.version DESC, pr.currency
LIMIT 1;

-- name: ListPersonalOfferCodes :many
-- The codes of the customer's live personal offers that discount plans, best
-- first: a percent before a fixed amount, then the larger value, then the one
-- that expires first.
SELECT c.normalized_code
FROM personal_offers o
JOIN promotions p ON p.id = o.promotion_id
JOIN promo_codes c ON c.promotion_id = p.id AND c.active
WHERE o.user_id = sqlc.arg(user_id) AND o.status = 'active'
  AND o.starts_at <= now() AND o.expires_at > now()
  -- An offer with a discount timer applies only once the customer activated it.
  AND (o.activation_hours IS NULL OR o.activated_at IS NOT NULL)
  AND p.active AND p.applies_to = 'plans' AND p.kind IN ('percent', 'fixed')
ORDER BY (p.kind = 'percent') DESC, p.value DESC, o.expires_at
LIMIT 20;

-- name: PromoDailyUsage :one
-- Bedolaga's limit of distinct promo codes a customer may use in a day: the
-- operator's limit from the marketing settings (zero is no limit), and how
-- many other codes the customer redeemed in the last 24 hours on orders that
-- did not close unpaid.
SELECT
  COALESCE((SELECT (s.document->>'promoDailyCodeLimit')::int FROM installation_settings s
    WHERE s.section = 'marketing' AND s.document->>'promoDailyCodeLimit' ~ '^[0-9]+$'), 0)::int AS daily_limit,
  (SELECT count(DISTINCT r.promo_code_id) FROM promo_redemptions r
    JOIN orders o ON o.id = r.order_id
    WHERE r.user_id = sqlc.arg(user_id) AND r.promo_code_id <> sqlc.arg(promo_code_id)
      AND r.redeemed_at > now() - interval '24 hours'
      AND o.state NOT IN ('cancelled', 'expired'))::int AS used_today;
