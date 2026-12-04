-- name: InsertPaymentAttempt :one
INSERT INTO payment_attempts (
  account_id, environment, payment_intent_id, gateway_id, payment_method_type,
  payer_ip, payer_user_agent, idempotency_key, expires_at
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8,
  LEAST(NOW() + INTERVAL '15 minutes', sqlc.arg(session_expires_at)::timestamptz)
)
RETURNING *;

-- name: GetPaymentAttempt :one
SELECT * FROM payment_attempts WHERE id = $1;

-- name: GetPaymentAttemptByIdempotencyKey :one
SELECT * FROM payment_attempts
WHERE account_id = $1 AND environment = $2 AND idempotency_key = $3;

-- name: GetActivePaymentAttempt :one
SELECT * FROM payment_attempts
WHERE payment_intent_id = $1
  AND status IN ('created', 'requires_action', 'processing', 'capturing');

-- name: LockPaymentAttempts :many
SELECT * FROM payment_attempts
WHERE payment_intent_id = $1
ORDER BY id
FOR UPDATE;

-- name: CountPaymentAttempts :one
SELECT COUNT(*) FROM payment_attempts WHERE payment_intent_id = $1;

-- name: ListPaymentAttempts :many
SELECT * FROM payment_attempts
WHERE payment_intent_id = $1
ORDER BY created_at;

-- name: UpdatePaymentAttempt :one
UPDATE payment_attempts
SET status = sqlc.arg(status)::payment_attempt_status,
    cancellation_reason = sqlc.narg(cancellation_reason),
    gateway_data = sqlc.arg(gateway_data),
    next_action = sqlc.narg(next_action),
    payment_method_details = sqlc.narg(payment_method_details),
    authentication_method = sqlc.narg(authentication_method),
    authentication_status = sqlc.narg(authentication_status),
    eci = sqlc.narg(eci),
    liability_shift = sqlc.narg(liability_shift),
    failure_code = sqlc.narg(failure_code),
    gateway_failure_code = sqlc.narg(gateway_failure_code),
    capturing_at = CASE
      WHEN sqlc.arg(status)::payment_attempt_status = 'capturing' AND capturing_at IS NULL THEN NOW()
      ELSE capturing_at
    END,
    updated_at = NOW()
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: ListPaymentAttemptsToReconcile :many
SELECT id, payment_intent_id FROM payment_attempts
WHERE status = 'capturing' AND capturing_at < NOW() - INTERVAL '1 minute'
ORDER BY capturing_at
LIMIT $1;

-- name: ListExpiredPaymentAttempts :many
SELECT id, payment_intent_id FROM payment_attempts
WHERE status IN ('created', 'requires_action', 'processing') AND expires_at < NOW()
ORDER BY expires_at
LIMIT $1;

-- name: ListStuckPaymentAttempts :many
SELECT id, payment_intent_id FROM payment_attempts
WHERE status = 'created' AND created_at < NOW() - INTERVAL '2 minutes'
ORDER BY created_at
LIMIT $1;
