-- name: CreateAccount :one
INSERT INTO accounts (organization_id, name)
VALUES ($1, $2)
RETURNING *;

-- name: GetAccountForUser :one
SELECT a.* FROM accounts a
JOIN organization_members m ON m.organization_id = a.organization_id
WHERE a.id = sqlc.arg(id)
  AND m.user_id = sqlc.arg(user_id)
  AND a.deleted_at IS NULL;

-- name: GetAccount :one
SELECT * FROM accounts WHERE id = $1 AND deleted_at IS NULL;
