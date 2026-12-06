-- name: UpsertUserByEmail :one
INSERT INTO users (name, email)
VALUES ($1, $2)
ON CONFLICT (email) DO UPDATE SET email = users.email
RETURNING *;

-- name: UserHasOrganization :one
SELECT EXISTS (SELECT 1 FROM organization_members WHERE user_id = $1);

-- name: GetUser :one
SELECT * FROM users WHERE id = $1;
