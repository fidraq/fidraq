-- name: CreateGateway :one
INSERT INTO gateways (id, account_id, environment, type, name, config, secret)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetGateway :one
SELECT * FROM gateways WHERE id = $1;

-- name: GetGatewayInScope :one
SELECT g.* FROM gateways g
WHERE g.id = sqlc.arg(id)
  AND g.deleted_at IS NULL
  AND g.account_id = ANY(sqlc.arg(account_ids)::uuid[]);

-- name: GetActiveGateway :one
SELECT * FROM gateways
WHERE account_id = $1 AND environment = $2 AND is_active AND deleted_at IS NULL;

-- name: ShareLockActiveGateway :one
SELECT * FROM gateways
WHERE id = $1 AND is_active AND deleted_at IS NULL
FOR SHARE;

-- name: ListGatewaysInScope :many
SELECT g.* FROM gateways g
WHERE g.account_id = sqlc.arg(account_id)
  AND g.environment = sqlc.arg(environment)
  AND g.deleted_at IS NULL
  AND g.account_id = ANY(sqlc.arg(account_ids)::uuid[])
  AND (sqlc.narg(before_id)::uuid IS NULL OR (g.created_at, g.id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)))
ORDER BY g.created_at DESC, g.id DESC
LIMIT sqlc.arg(page_size);

-- name: ListActiveGateways :many
SELECT * FROM gateways
WHERE is_active AND deleted_at IS NULL
ORDER BY id;

-- name: RenameGateway :one
UPDATE gateways SET name = $2, updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL
RETURNING *;

-- name: SetGatewayCapabilities :one
UPDATE gateways
SET capabilities = sqlc.arg(capabilities),
    capabilities_checked_at = NOW(), check_failed_at = NULL, check_error = NULL, updated_at = NOW()
WHERE id = sqlc.arg(id) AND secret = sqlc.arg(checked_secret) AND deleted_at IS NULL
RETURNING *;

-- name: RotateGatewaySecret :one
UPDATE gateways
SET secret = sqlc.arg(secret), capabilities = sqlc.arg(capabilities),
    capabilities_checked_at = NOW(), check_failed_at = NULL, check_error = NULL, updated_at = NOW()
WHERE id = sqlc.arg(id) AND secret = sqlc.arg(checked_secret) AND deleted_at IS NULL
RETURNING *;

-- name: SetGatewayCheckFailed :one
UPDATE gateways
SET check_failed_at = NOW(), check_error = sqlc.arg(check_error), updated_at = NOW()
WHERE id = sqlc.arg(id) AND secret = sqlc.arg(checked_secret) AND deleted_at IS NULL
RETURNING *;

-- name: ActivateGateway :one
UPDATE gateways SET is_active = true, updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL AND capabilities_checked_at IS NOT NULL AND check_failed_at IS NULL
RETURNING *;

-- name: LockAccountGateways :exec
SELECT id FROM gateways
WHERE account_id = $1 AND environment = $2 AND deleted_at IS NULL
FOR UPDATE;

-- name: DeactivateOtherGateways :exec
UPDATE gateways SET is_active = false, updated_at = NOW()
WHERE account_id = $1 AND environment = $2 AND is_active AND deleted_at IS NULL AND id <> sqlc.arg(keep);

-- name: DeactivateGateway :one
UPDATE gateways SET is_active = false, updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL
RETURNING *;

-- name: DeleteGateway :exec
UPDATE gateways SET is_active = false, deleted_at = NOW(), updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL;
