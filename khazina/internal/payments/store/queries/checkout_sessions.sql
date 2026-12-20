-- name: CreateCheckoutSession :one
INSERT INTO checkout_sessions (
  account_id, environment, payment_intent_id, payment_link_id,
  customer_name, customer_phone, customer_email, expires_at,
  ui_mode, return_url, idempotency_key, request_hash
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12
)
RETURNING *;

-- name: FindCheckoutSessionByIdempotencyKey :one
SELECT * FROM checkout_sessions WHERE account_id = $1 AND environment = $2 AND idempotency_key = $3;

-- name: GetCheckoutSession :one
SELECT * FROM checkout_sessions WHERE id = $1;

-- name: GetCheckoutSessionInScope :one
SELECT s.* FROM checkout_sessions s
WHERE s.id = sqlc.arg(id)
  AND s.account_id = ANY(sqlc.arg(account_ids)::uuid[]);

-- name: GetCheckoutSessionByPaymentIntent :one
SELECT * FROM checkout_sessions WHERE payment_intent_id = $1;

-- name: ListCheckoutSessionsByPaymentIntentIDs :many
SELECT * FROM checkout_sessions WHERE payment_intent_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: LockCheckoutSessionByPaymentIntent :one
SELECT * FROM checkout_sessions WHERE payment_intent_id = $1 FOR UPDATE;

-- name: ListCheckoutSessionsInScope :many
SELECT s.* FROM checkout_sessions s
WHERE s.account_id = sqlc.arg(account_id)
  AND s.environment = sqlc.arg(environment)
  AND s.account_id = ANY(sqlc.arg(account_ids)::uuid[])
  AND (sqlc.narg(payment_link_id)::uuid IS NULL OR s.payment_link_id = sqlc.narg(payment_link_id))
  AND (sqlc.narg(before_id)::uuid IS NULL OR (s.created_at, s.id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)))
ORDER BY s.created_at DESC, s.id DESC
LIMIT sqlc.arg(page_size);

-- name: ListCheckoutSessionsForIntentInScope :many
SELECT s.* FROM checkout_sessions s
WHERE s.payment_intent_id = sqlc.arg(payment_intent_id)
  AND s.account_id = sqlc.arg(account_id)
  AND s.environment = sqlc.arg(environment)
  AND s.account_id = ANY(sqlc.arg(account_ids)::uuid[])
  AND (sqlc.narg(payment_link_id)::uuid IS NULL OR s.payment_link_id = sqlc.narg(payment_link_id))
  AND (sqlc.narg(before_id)::uuid IS NULL OR (s.created_at, s.id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)));

-- name: UpdateCheckoutSessionStatus :one
UPDATE checkout_sessions
SET status = sqlc.arg(status),
    completed_at = sqlc.narg(completed_at),
    canceled_at = sqlc.narg(canceled_at),
    updated_at = NOW()
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: ListCheckoutSessionsToExpire :many
SELECT id, expires_at FROM checkout_sessions
WHERE status = 'open' AND expires_at < sqlc.arg(now)::timestamptz
  AND (expires_at, id) > (sqlc.arg(after_at)::timestamptz, sqlc.arg(after_id)::uuid)
ORDER BY expires_at, id
LIMIT sqlc.arg(page_size);
