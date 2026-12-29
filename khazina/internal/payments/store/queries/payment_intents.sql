-- name: CreatePaymentIntent :one
INSERT INTO payment_intents (account_id, environment, amount_minor, currency, description, external_id, metadata, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
RETURNING *;

-- name: GetPaymentIntent :one
SELECT * FROM payment_intents WHERE id = $1;

-- name: GetPaymentIntentInScope :one
SELECT pi.* FROM payment_intents pi
WHERE pi.id = sqlc.arg(id)
  AND pi.account_id = ANY(sqlc.arg(account_ids)::uuid[]);

-- name: ListPaymentIntentsByIDs :many
SELECT * FROM payment_intents WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: LockPaymentIntent :one
SELECT * FROM payment_intents WHERE id = $1 FOR UPDATE;

-- name: ListPaymentIntentsInScope :many
SELECT pi.* FROM payment_intents pi
WHERE pi.account_id = sqlc.arg(account_id)
  AND pi.environment = sqlc.arg(environment)
  AND pi.account_id = ANY(sqlc.arg(account_ids)::uuid[])
  AND (coalesce(cardinality(sqlc.arg(statuses)::text[]), 0) = 0 OR pi.status = ANY(sqlc.arg(statuses)::text[]::payment_intent_status[]))
  AND (sqlc.narg(external_id)::text IS NULL OR pi.external_id = sqlc.narg(external_id))
  AND (sqlc.narg(currency)::text IS NULL OR pi.currency = sqlc.narg(currency))
  AND (sqlc.narg(amount_minor)::bigint IS NULL OR pi.amount_minor = sqlc.narg(amount_minor))
  AND (sqlc.narg(payer_email)::text IS NULL OR pi.id IN (
    SELECT s.payment_intent_id FROM checkout_sessions s
    WHERE s.account_id = sqlc.arg(account_id) AND s.environment = sqlc.arg(environment) AND lower(s.customer_email) = lower(sqlc.narg(payer_email))
    UNION
    SELECT a.payment_intent_id FROM payment_attempts a
    WHERE a.account_id = sqlc.arg(account_id) AND a.environment = sqlc.arg(environment) AND lower(a.customer_email) = lower(sqlc.narg(payer_email))
  ))
  AND (sqlc.narg(attention_since)::timestamptz IS NULL OR (
    pi.created_at >= sqlc.narg(attention_since)::timestamptz
    AND (
      (pi.status = 'requires_payment_method' AND EXISTS (
        SELECT 1 FROM payment_attempts f WHERE f.payment_intent_id = pi.id AND f.status = 'failed'
      ))
      OR (pi.status = 'processing' AND pi.updated_at < sqlc.narg(stuck_before)::timestamptz)
    )
    AND NOT EXISTS (
      SELECT 1 FROM checkout_sessions d
      WHERE d.payment_intent_id = pi.id AND d.status = 'open' AND d.expires_at <= sqlc.narg(attention_now)::timestamptz
    )
  ))
  AND (sqlc.narg(before_id)::uuid IS NULL OR (pi.created_at, pi.id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)))
ORDER BY pi.created_at DESC, pi.id DESC
LIMIT sqlc.arg(page_size);

-- name: UpdatePaymentIntentStatus :one
UPDATE payment_intents
SET status = sqlc.arg(status),
    cancellation_reason = sqlc.narg(cancellation_reason),
    succeeded_at = sqlc.narg(succeeded_at),
    canceled_at = sqlc.narg(canceled_at),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
RETURNING *;
