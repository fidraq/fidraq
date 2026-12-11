-- name: CreateSession :exec
INSERT INTO sessions (user_id, secret_hash, last_used_at, idle_expires_at, expires_at, created_at)
VALUES ($1, $2, $3, $4, $5, $3);

-- name: FindSession :one
SELECT id, user_id, last_used_at, expires_at FROM sessions
WHERE secret_hash = $1 AND idle_expires_at > sqlc.arg(now) AND expires_at > sqlc.arg(now);

-- name: TouchSession :exec
UPDATE sessions SET last_used_at = $2, idle_expires_at = $3 WHERE id = $1;

-- name: DeleteSessionBySecret :exec
DELETE FROM sessions WHERE secret_hash = $1;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE idle_expires_at <= sqlc.arg(now) OR expires_at <= sqlc.arg(now);
