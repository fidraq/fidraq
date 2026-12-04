-- name: CreatePaymentIntent :one
INSERT INTO payment_intents (account_id, environment, amount_minor, currency, description, external_id)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetPaymentIntent :one
SELECT * FROM payment_intents WHERE id = $1;

-- name: GetPaymentIntentForUser :one
SELECT pi.* FROM payment_intents pi
WHERE pi.id = sqlc.arg(id)
  AND pi.account_id IN (
    SELECT a.id FROM accounts a
    JOIN organization_members m ON m.organization_id = a.organization_id
    WHERE m.user_id = sqlc.arg(user_id)
  );

-- name: LockPaymentIntent :one
SELECT * FROM payment_intents WHERE id = $1 FOR UPDATE;

-- name: ListPaymentIntentsForUser :many
SELECT pi.* FROM payment_intents pi
WHERE pi.account_id = sqlc.arg(account_id)
  AND pi.environment = sqlc.arg(environment)
  AND pi.account_id IN (
    SELECT a.id FROM accounts a
    JOIN organization_members m ON m.organization_id = a.organization_id
    WHERE m.user_id = sqlc.arg(user_id)
  )
  AND (sqlc.narg(status)::payment_intent_status IS NULL OR pi.status = sqlc.narg(status))
  AND (sqlc.narg(external_id)::text IS NULL OR pi.external_id = sqlc.narg(external_id))
  AND (sqlc.narg(before_created_at)::timestamptz IS NULL OR pi.created_at < sqlc.narg(before_created_at))
ORDER BY pi.created_at DESC
LIMIT sqlc.arg(page_size);

-- name: UpdatePaymentIntentStatus :one
UPDATE payment_intents
SET status = sqlc.arg(status)::payment_intent_status,
    cancellation_reason = sqlc.narg(cancellation_reason),
    succeeded_at = CASE WHEN sqlc.arg(status)::payment_intent_status = 'succeeded' THEN NOW() ELSE succeeded_at END,
    canceled_at = CASE WHEN sqlc.arg(status)::payment_intent_status = 'canceled' THEN NOW() ELSE canceled_at END,
    updated_at = NOW()
WHERE id = sqlc.arg(id)
RETURNING *;
