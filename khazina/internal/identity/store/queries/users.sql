-- name: UpsertUserByEmail :one
INSERT INTO users (email, created_at, updated_at)
VALUES ($1, $2, $2)
ON CONFLICT (email) DO UPDATE SET email = users.email
RETURNING *;

-- name: LockUser :one
SELECT id FROM users WHERE id = $1 FOR UPDATE;

-- name: SetUserName :exec
UPDATE users SET name = $2, updated_at = $3 WHERE id = $1;

-- name: GetUser :one
SELECT * FROM users WHERE id = $1;
