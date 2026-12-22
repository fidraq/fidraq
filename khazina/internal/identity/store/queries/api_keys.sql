-- name: LockAccount :one
SELECT id FROM accounts WHERE id = $1 AND deleted_at IS NULL FOR UPDATE;

-- name: CountActiveAPIKeys :one
SELECT count(*) FROM api_keys WHERE account_id = $1 AND environment = $2 AND revoked_at IS NULL;

-- name: CreateAPIKey :one
INSERT INTO api_keys (account_id, environment, name, secret_hash, secret_hint, created_by, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: ListAPIKeys :many
SELECT k.*, u.name AS creator_name, u.email AS creator_email FROM api_keys k
JOIN users u ON u.id = k.created_by
WHERE k.account_id = $1 AND k.environment = $2 AND k.revoked_at IS NULL
ORDER BY k.created_at DESC, k.id DESC;

-- name: GetAPIKeyForRevoke :one
SELECT * FROM api_keys WHERE id = $1 AND revoked_at IS NULL FOR UPDATE;

-- name: RevokeAPIKey :exec
UPDATE api_keys SET revoked_at = $2 WHERE id = $1;

-- name: FindAPIKeyBySecretHash :one
SELECT k.id, k.account_id, k.environment, (k.last_used_at IS NULL OR k.last_used_at <= now() - interval '1 minute')::boolean AS stale FROM api_keys k
JOIN accounts a ON a.id = k.account_id
JOIN organizations o ON o.id = a.organization_id
WHERE k.secret_hash = $1 AND k.revoked_at IS NULL AND a.deleted_at IS NULL AND o.deleted_at IS NULL;

-- name: TouchAPIKey :exec
UPDATE api_keys SET last_used_at = now() WHERE id = $1 AND (last_used_at IS NULL OR last_used_at <= now() - interval '1 minute');
