-- name: CreateAccount :one
INSERT INTO accounts (organization_id, name, created_at, updated_at)
VALUES ($1, $2, $3, $3)
RETURNING *;

-- name: GetAccount :one
SELECT * FROM accounts WHERE id = $1 AND deleted_at IS NULL;

-- name: ListAccountRolesForUser :many
SELECT a.id AS account_id, m.role FROM accounts a
JOIN organization_members m ON m.organization_id = a.organization_id
WHERE m.user_id = $1
  AND a.deleted_at IS NULL;

-- name: GetAccountRole :one
SELECT m.role FROM accounts a
JOIN organizations o ON o.id = a.organization_id
JOIN organization_members m ON m.organization_id = a.organization_id
WHERE a.id = $1 AND m.user_id = $2 AND a.deleted_at IS NULL AND o.deleted_at IS NULL;

-- name: RenameAccount :exec
UPDATE accounts SET name = $2, updated_at = $3 WHERE id = $1;
