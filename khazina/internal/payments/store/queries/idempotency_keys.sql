-- name: FindIdempotencyKey :one
SELECT * FROM idempotency_keys
WHERE account_id = $1 AND environment = $2 AND key = $3 AND expires_at > sqlc.arg(now);

-- name: DeleteExpiredIdempotencyKey :exec
DELETE FROM idempotency_keys
WHERE account_id = $1 AND environment = $2 AND key = $3 AND expires_at <= sqlc.arg(now);

-- name: CreateIdempotencyKey :exec
INSERT INTO idempotency_keys (account_id, environment, key, operation, request_hash, resource_id, created_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: DeleteIdempotencyKeysExpiredBy :execrows
DELETE FROM idempotency_keys WHERE expires_at <= sqlc.arg(now);
