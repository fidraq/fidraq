-- name: CreateAccount :one
INSERT INTO accounts (organization_id, name)
VALUES ($1, $2)
RETURNING *;

-- name: GetAccount :one
SELECT * FROM accounts WHERE id = $1 AND deleted_at IS NULL;

-- name: ListAccountRolesForUser :many
SELECT a.id AS account_id, m.role FROM accounts a
JOIN organization_members m ON m.organization_id = a.organization_id
WHERE m.user_id = $1
  AND a.deleted_at IS NULL;
