-- name: CreatePaymentLink :one
INSERT INTO payment_links (account_id, environment, amount_minor, currency, description, expires_at)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetPaymentLinkForVisitor :one
SELECT l.* FROM payment_links l
JOIN accounts a ON a.id = l.account_id
WHERE l.id = $1 AND a.deleted_at IS NULL;

-- name: ShareLockPaymentLink :one
SELECT * FROM payment_links WHERE id = $1 FOR SHARE;

-- name: LockPaymentLink :one
SELECT * FROM payment_links WHERE id = $1 FOR UPDATE;

-- name: GetPaymentLinkForUser :one
SELECT l.* FROM payment_links l
WHERE l.id = sqlc.arg(id)
  AND l.account_id IN (
    SELECT a.id FROM accounts a
    JOIN organization_members m ON m.organization_id = a.organization_id
    WHERE m.user_id = sqlc.arg(user_id)
      AND a.deleted_at IS NULL
  );

-- name: ListPaymentLinksForUser :many
SELECT l.* FROM payment_links l
WHERE l.account_id = sqlc.arg(account_id)
  AND l.environment = sqlc.arg(environment)
  AND l.account_id IN (
    SELECT a.id FROM accounts a
    JOIN organization_members m ON m.organization_id = a.organization_id
    WHERE m.user_id = sqlc.arg(user_id)
      AND a.deleted_at IS NULL
  )
  AND (sqlc.narg(before_id)::uuid IS NULL OR (l.created_at, l.id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)))
ORDER BY l.created_at DESC, l.id DESC
LIMIT sqlc.arg(page_size);

-- name: UpdatePaymentLink :one
UPDATE payment_links
SET is_active = $2, expires_at = $3, updated_at = NOW()
WHERE id = $1
RETURNING *;
