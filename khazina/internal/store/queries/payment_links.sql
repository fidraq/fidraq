-- name: CreatePaymentLink :one
INSERT INTO payment_links (account_id, environment, amount_minor, currency, description, expires_at)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetPaymentLink :one
SELECT * FROM payment_links WHERE id = $1;

-- name: GetPaymentLinkForUser :one
SELECT l.* FROM payment_links l
WHERE l.id = sqlc.arg(id)
  AND l.account_id IN (
    SELECT a.id FROM accounts a
    JOIN organization_members m ON m.organization_id = a.organization_id
    WHERE m.user_id = sqlc.arg(user_id)
  );

-- name: ListPaymentLinksForUser :many
SELECT l.* FROM payment_links l
WHERE l.account_id = sqlc.arg(account_id)
  AND l.environment = sqlc.arg(environment)
  AND l.account_id IN (
    SELECT a.id FROM accounts a
    JOIN organization_members m ON m.organization_id = a.organization_id
    WHERE m.user_id = sqlc.arg(user_id)
  )
  AND (sqlc.narg(before_created_at)::timestamptz IS NULL OR l.created_at < sqlc.narg(before_created_at))
ORDER BY l.created_at DESC
LIMIT sqlc.arg(page_size);

-- name: UpdatePaymentLink :one
UPDATE payment_links
SET is_active = $2, expires_at = $3, updated_at = NOW()
WHERE id = $1
RETURNING *;
