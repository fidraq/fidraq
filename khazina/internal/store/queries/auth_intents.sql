-- name: CreateAuthIntent :exec
INSERT INTO auth_intents (email, token_hash, expires_at)
VALUES ($1, $2, NOW() + INTERVAL '15 minutes')
ON CONFLICT (email) DO UPDATE
SET token_hash = EXCLUDED.token_hash,
    expires_at = EXCLUDED.expires_at;

-- name: ConsumeAuthIntent :one
DELETE FROM auth_intents
WHERE token_hash = $1
  AND expires_at > NOW()
RETURNING email;
