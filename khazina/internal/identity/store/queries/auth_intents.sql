-- name: CreateAuthIntent :exec
INSERT INTO auth_intents (email, token_hash, expires_at)
VALUES ($1, $2, $3)
ON CONFLICT (email) DO UPDATE
SET token_hash = EXCLUDED.token_hash,
    expires_at = EXCLUDED.expires_at;

-- name: ConsumeAuthIntent :one
DELETE FROM auth_intents
WHERE token_hash = sqlc.arg(token_hash)
  AND expires_at > sqlc.arg(now)::timestamptz
RETURNING email;
