-- name: CreateUserSession :one
INSERT INTO user_sessions (user_id, current_jti_hash, expires_at)
VALUES ($1, $2, $3)
RETURNING *;

-- name: LockUserSession :one
SELECT * FROM user_sessions
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND expires_at > sqlc.arg(now)::timestamptz
FOR UPDATE;

-- name: RotateUserSession :exec
UPDATE user_sessions
SET current_jti_hash = $2, expires_at = $3
WHERE id = $1;

-- name: DeleteUserSession :exec
DELETE FROM user_sessions
WHERE id = $1 AND user_id = $2;
