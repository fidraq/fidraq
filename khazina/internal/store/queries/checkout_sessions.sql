-- name: CreateCheckoutSession :one
INSERT INTO checkout_sessions (
  account_id, environment, payment_intent_id, payment_link_id,
  customer_name, customer_phone, customer_email, expires_at,
  ui_mode, return_url
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
RETURNING *;

-- name: GetCheckoutSession :one
SELECT * FROM checkout_sessions WHERE id = $1;

-- name: GetCheckoutSessionForUser :one
SELECT s.* FROM checkout_sessions s
WHERE s.id = sqlc.arg(id)
  AND s.account_id IN (
    SELECT a.id FROM accounts a
    JOIN organization_members m ON m.organization_id = a.organization_id
    WHERE m.user_id = sqlc.arg(user_id)
      AND a.deleted_at IS NULL
  );

-- name: GetCheckoutSessionForCustomer :one
SELECT s.* FROM checkout_sessions s
JOIN accounts a ON a.id = s.account_id
WHERE s.id = $1 AND a.deleted_at IS NULL;

-- name: GetCheckoutSessionByPaymentIntent :one
SELECT * FROM checkout_sessions WHERE payment_intent_id = $1;

-- name: ListCheckoutSessionsByPaymentIntentIDs :many
SELECT * FROM checkout_sessions WHERE payment_intent_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: LockCheckoutSessionByPaymentIntent :one
SELECT * FROM checkout_sessions WHERE payment_intent_id = $1 FOR UPDATE;

-- name: ListCheckoutSessionsForUser :many
SELECT s.* FROM checkout_sessions s
WHERE s.account_id = sqlc.arg(account_id)
  AND s.environment = sqlc.arg(environment)
  AND s.account_id IN (
    SELECT a.id FROM accounts a
    JOIN organization_members m ON m.organization_id = a.organization_id
    WHERE m.user_id = sqlc.arg(user_id)
      AND a.deleted_at IS NULL
  )
  AND (sqlc.narg(payment_link_id)::uuid IS NULL OR s.payment_link_id = sqlc.narg(payment_link_id))
  AND (sqlc.narg(before_id)::uuid IS NULL OR (s.created_at, s.id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)))
ORDER BY s.created_at DESC, s.id DESC
LIMIT sqlc.arg(page_size);

-- name: UpdateCheckoutSessionStatus :one
UPDATE checkout_sessions
SET status = sqlc.arg(status),
    completed_at = sqlc.narg(completed_at),
    canceled_at = sqlc.narg(canceled_at),
    updated_at = NOW()
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: ListCheckoutSessionsToExpire :many
SELECT id, payment_intent_id FROM checkout_sessions
WHERE status = 'open' AND expires_at < sqlc.arg(now)::timestamptz
ORDER BY expires_at
LIMIT sqlc.arg(page_size);
