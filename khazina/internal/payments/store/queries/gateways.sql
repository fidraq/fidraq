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

-- name: GetRoutedGateway :one
SELECT g.* FROM gateway_routes r
JOIN gateways g ON g.id = r.gateway_id
WHERE r.account_id = $1 AND r.environment = $2 AND r.currency = $3 AND g.deleted_at IS NULL;

-- name: CountGatewayRoutes :one
SELECT count(*)::bigint FROM gateway_routes WHERE account_id = $1 AND environment = $2;

-- name: ShareLockGateway :one
SELECT * FROM gateways WHERE id = $1 AND deleted_at IS NULL FOR SHARE;

-- name: GatewayTakesCurrency :one
SELECT EXISTS (SELECT 1 FROM gateway_routes WHERE gateway_id = $1 AND currency = $2);

-- name: ListGatewayRoutes :many
SELECT * FROM gateway_routes
WHERE account_id = $1 AND environment = $2
ORDER BY created_at, currency;

-- name: ListRoutesOfGateways :many
SELECT * FROM gateway_routes WHERE gateway_id = ANY(sqlc.arg(ids)::uuid[]) ORDER BY currency;

-- name: RouteCurrencies :many
INSERT INTO gateway_routes (account_id, environment, currency, gateway_id)
SELECT sqlc.arg(account_id), sqlc.arg(environment), unnest(sqlc.arg(currencies)::text[]), sqlc.arg(gateway_id)
ON CONFLICT (account_id, environment, currency) DO UPDATE SET gateway_id = EXCLUDED.gateway_id, created_at = NOW()
WHERE gateway_routes.gateway_id <> EXCLUDED.gateway_id
RETURNING *;

-- name: RouteFreeCurrencies :many
INSERT INTO gateway_routes (account_id, environment, currency, gateway_id)
SELECT sqlc.arg(account_id), sqlc.arg(environment), unnest(sqlc.arg(currencies)::text[]), sqlc.arg(gateway_id)
ON CONFLICT (account_id, environment, currency) DO NOTHING
RETURNING *;

-- name: UnrouteGateway :many
DELETE FROM gateway_routes WHERE gateway_id = $1 RETURNING *;

-- name: UnrouteCurrenciesOfGateway :many
DELETE FROM gateway_routes
WHERE gateway_id = sqlc.arg(gateway_id) AND NOT (currency = ANY(sqlc.arg(keep)::text[]))
RETURNING *;

-- name: TouchGateways :exec
UPDATE gateways SET updated_at = NOW() WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: ListGatewaysInScope :many
SELECT g.* FROM gateways g
WHERE g.account_id = sqlc.arg(account_id)
  AND g.environment = sqlc.arg(environment)
  AND g.deleted_at IS NULL
  AND g.account_id = ANY(sqlc.arg(account_ids)::uuid[])
  AND (sqlc.narg(before_id)::uuid IS NULL OR (g.created_at, g.id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)))
ORDER BY g.created_at DESC, g.id DESC
LIMIT sqlc.arg(page_size);

-- name: ListRoutedGateways :many
SELECT g.* FROM gateways g
WHERE g.deleted_at IS NULL AND EXISTS (SELECT 1 FROM gateway_routes r WHERE r.gateway_id = g.id)
ORDER BY g.id;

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

-- name: GetRoutableGateway :one
SELECT * FROM gateways
WHERE id = $1 AND deleted_at IS NULL AND capabilities_checked_at IS NOT NULL AND check_failed_at IS NULL;

-- name: LockAccountGateways :exec
SELECT id FROM gateways
WHERE account_id = $1 AND environment = $2 AND deleted_at IS NULL
ORDER BY id
FOR UPDATE;

-- name: DeleteGateway :exec
UPDATE gateways SET deleted_at = NOW(), updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL;
