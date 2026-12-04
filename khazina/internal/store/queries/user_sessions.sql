-- name: CreateUserSession :one
INSERT INTO user_sessions (user_id, current_jti_hash, expires_at)
VALUES ($1, $2, NOW() + INTERVAL '30 days')
RETURNING *;

-- name: LockUserSession :one
SELECT * FROM user_sessions
WHERE id = $1 AND user_id = $2 AND expires_at > NOW()
FOR UPDATE;

-- name: RotateUserSession :exec
UPDATE user_sessions
SET current_jti_hash = $2, expires_at = NOW() + INTERVAL '30 days'
WHERE id = $1;

-- name: DeleteUserSession :exec
DELETE FROM user_sessions
WHERE id = $1 AND user_id = $2;
