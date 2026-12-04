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
      AND a.deleted_at IS NULL
  );

-- name: ListPaymentIntentsByIDs :many
SELECT * FROM payment_intents WHERE id = ANY(sqlc.arg(ids)::uuid[]);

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
      AND a.deleted_at IS NULL
  )
  AND (sqlc.narg(status)::payment_intent_status IS NULL OR pi.status = sqlc.narg(status))
  AND (sqlc.narg(external_id)::text IS NULL OR pi.external_id = sqlc.narg(external_id))
  AND (sqlc.narg(before_id)::uuid IS NULL OR (pi.created_at, pi.id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)))
ORDER BY pi.created_at DESC, pi.id DESC
LIMIT sqlc.arg(page_size);

-- name: UpdatePaymentIntentStatus :one
UPDATE payment_intents
SET status = sqlc.arg(status),
    cancellation_reason = sqlc.narg(cancellation_reason),
    succeeded_at = sqlc.narg(succeeded_at),
    canceled_at = sqlc.narg(canceled_at),
    updated_at = NOW()
WHERE id = sqlc.arg(id)
RETURNING *;
