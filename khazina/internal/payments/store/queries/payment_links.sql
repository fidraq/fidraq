-- name: CreatePaymentLink :one
INSERT INTO payment_links (account_id, environment, amount_minor, currency, description, metadata, expires_at, name_field, email_field, phone_field)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING *;

-- name: GetPaymentLink :one
SELECT * FROM payment_links WHERE id = $1;

-- name: ShareLockPaymentLink :one
SELECT * FROM payment_links WHERE id = $1 FOR SHARE;

-- name: LockPaymentLink :one
SELECT * FROM payment_links WHERE id = $1 FOR UPDATE;

-- name: GetPaymentLinkInScope :one
SELECT l.* FROM payment_links l
WHERE l.id = sqlc.arg(id)
  AND l.account_id = ANY(sqlc.arg(account_ids)::uuid[]);

-- name: ListPaymentLinksInScope :many
SELECT l.* FROM payment_links l
WHERE l.account_id = sqlc.arg(account_id)
  AND l.environment = sqlc.arg(environment)
  AND l.account_id = ANY(sqlc.arg(account_ids)::uuid[])
  AND (sqlc.narg(before_id)::uuid IS NULL OR (l.created_at, l.id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)))
ORDER BY l.created_at DESC, l.id DESC
LIMIT sqlc.arg(page_size);

-- name: UpdatePaymentLink :one
UPDATE payment_links
SET is_active = sqlc.arg(is_active), expires_at = sqlc.arg(expires_at), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id)
RETURNING *;
