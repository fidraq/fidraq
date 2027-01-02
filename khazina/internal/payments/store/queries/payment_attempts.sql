-- name: InsertPaymentAttempt :one
INSERT INTO payment_attempts (
  id, account_id, environment, payment_intent_id, gateway_id, gateway_reference, payment_method_type,
  payment_method_details, payer_ip, payer_user_agent, idempotency_key, expires_at,
  customer_name, customer_phone, customer_email, request_hash, created_at, updated_at
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, sqlc.arg(created_at), sqlc.arg(created_at)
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

-- name: ListPaymentAttemptsByIntentIDs :many
SELECT * FROM payment_attempts
WHERE payment_intent_id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY created_at, id;

-- name: ListPaymentAttempts :many
SELECT * FROM payment_attempts
WHERE payment_intent_id = $1
ORDER BY created_at, id;

-- name: ListPaymentAttemptsPage :many
SELECT * FROM payment_attempts
WHERE payment_intent_id = sqlc.arg(payment_intent_id)
  AND (sqlc.narg(before_id)::uuid IS NULL OR (created_at, id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size);

-- name: UpdatePaymentAttempt :one
UPDATE payment_attempts
SET status = sqlc.arg(status),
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
    capturing_at = sqlc.narg(capturing_at),
    capture_sent_at = sqlc.narg(capture_sent_at),
    expires_at = sqlc.arg(expires_at),
    version = version + 1,
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND version = sqlc.arg(version)
RETURNING *;

-- name: MarkPaymentAttemptStarted :one
UPDATE payment_attempts
SET started_at = sqlc.arg(started_at), version = version + 1, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: ListPaymentAttemptsToReconcile :many
SELECT id, capturing_at FROM payment_attempts
WHERE status = 'capturing' AND capturing_at < sqlc.arg(captured_before)::timestamptz
  AND (capturing_at, id) > (sqlc.arg(after_at)::timestamptz, sqlc.arg(after_id)::uuid)
ORDER BY capturing_at, id
LIMIT sqlc.arg(page_size);

-- name: ListPaymentAttemptsAboutToExpire :many
SELECT id, expires_at FROM payment_attempts
WHERE status IN ('requires_action', 'processing')
  AND expires_at > sqlc.arg(now)::timestamptz AND expires_at < sqlc.arg(expires_before)::timestamptz
  AND (expires_at, id) > (sqlc.arg(after_at)::timestamptz, sqlc.arg(after_id)::uuid)
ORDER BY expires_at, id
LIMIT sqlc.arg(page_size);

-- name: ListExpiredPaymentAttempts :many
SELECT id, expires_at FROM payment_attempts
WHERE status IN ('created', 'requires_action', 'processing') AND expires_at < sqlc.arg(now)::timestamptz
  AND (expires_at, id) > (sqlc.arg(after_at)::timestamptz, sqlc.arg(after_id)::uuid)
ORDER BY expires_at, id
LIMIT sqlc.arg(page_size);

-- name: ListStuckPaymentAttempts :many
SELECT id, created_at FROM payment_attempts
WHERE status = 'created' AND created_at < sqlc.arg(created_before)::timestamptz
  AND (created_at, id) > (sqlc.arg(after_at)::timestamptz, sqlc.arg(after_id)::uuid)
ORDER BY created_at, id
LIMIT sqlc.arg(page_size);

-- name: CountUnresolvedCaptures :many
SELECT environment, COUNT(*) AS captures FROM payment_attempts
WHERE status = 'capturing' AND capturing_at < sqlc.arg(captured_before)::timestamptz
GROUP BY environment;
