-- name: CreateGateway :one
INSERT INTO gateways (account_id, environment, type, name, config, secret)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetGateway :one
SELECT * FROM gateways WHERE id = $1;

-- name: GetGatewayForUser :one
SELECT g.* FROM gateways g
WHERE g.id = sqlc.arg(id)
  AND g.deleted_at IS NULL
  AND g.account_id IN (
    SELECT a.id FROM accounts a
    JOIN organization_members m ON m.organization_id = a.organization_id
    WHERE m.user_id = sqlc.arg(user_id)
  );

-- name: GetActiveGateway :one
SELECT * FROM gateways
WHERE account_id = $1 AND environment = $2 AND is_active AND deleted_at IS NULL;

-- name: ListGatewaysForUser :many
SELECT g.* FROM gateways g
WHERE g.account_id = sqlc.arg(account_id)
  AND g.environment = sqlc.arg(environment)
  AND g.deleted_at IS NULL
  AND g.account_id IN (
    SELECT a.id FROM accounts a
    JOIN organization_members m ON m.organization_id = a.organization_id
    WHERE m.user_id = sqlc.arg(user_id)
  )
ORDER BY g.created_at;

-- name: ListActiveGateways :many
SELECT * FROM gateways
WHERE is_active AND deleted_at IS NULL
ORDER BY id;

-- name: RenameGateway :one
UPDATE gateways SET name = $2, updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL
RETURNING *;

-- name: SetGatewayVerified :one
UPDATE gateways
SET secret = $2, capabilities = $3, capabilities_checked_at = NOW(), updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL
RETURNING *;

-- name: SetGatewayCapabilities :one
UPDATE gateways
SET capabilities = $2, capabilities_checked_at = NOW(), updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL
RETURNING *;

-- name: ActivateGateway :one
UPDATE gateways SET is_active = true, updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL
RETURNING *;

-- name: DeactivateGateway :one
UPDATE gateways SET is_active = false, updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL
RETURNING *;

-- name: DeleteGateway :exec
UPDATE gateways SET is_active = false, deleted_at = NOW(), updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL;
