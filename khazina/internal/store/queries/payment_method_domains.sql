-- name: CreatePaymentMethodDomain :one
INSERT INTO payment_method_domains (account_id, environment, domain_name, enabled)
VALUES ($1, $2, $3, $4)
ON CONFLICT (account_id, environment, domain_name) DO NOTHING
RETURNING *;

-- name: GetPaymentMethodDomainForUser :one
SELECT d.* FROM payment_method_domains d
WHERE d.id = sqlc.arg(id)
  AND d.account_id IN (
    SELECT a.id FROM accounts a
    JOIN organization_members m ON m.organization_id = a.organization_id
    WHERE m.user_id = sqlc.arg(user_id)
      AND a.deleted_at IS NULL
  );

-- name: ListPaymentMethodDomainsForUser :many
SELECT d.* FROM payment_method_domains d
WHERE d.account_id = sqlc.arg(account_id)
  AND d.environment = sqlc.arg(environment)
  AND d.account_id IN (
    SELECT a.id FROM accounts a
    JOIN organization_members m ON m.organization_id = a.organization_id
    WHERE m.user_id = sqlc.arg(user_id)
      AND a.deleted_at IS NULL
  )
  AND (sqlc.narg(before_id)::uuid IS NULL OR (d.created_at, d.id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)))
ORDER BY d.created_at DESC, d.id DESC
LIMIT sqlc.arg(page_size);

-- name: SetPaymentMethodDomainEnabled :one
UPDATE payment_method_domains SET enabled = $2, updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: ListEnabledPaymentMethodDomains :many
SELECT domain_name FROM payment_method_domains
WHERE account_id = $1 AND environment = $2 AND enabled
ORDER BY domain_name;
