-- name: CreateWebhookEndpoint :one
INSERT INTO webhook_endpoints (id, account_id, environment, url, description, event_types, secret, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
RETURNING *;

-- name: LockAccountWebhooks :exec
SELECT pg_advisory_xact_lock(sqlc.arg(key)::bigint);

-- name: CountWebhookEndpoints :one
SELECT count(*) FROM webhook_endpoints WHERE account_id = $1 AND environment = $2;

-- name: ListWebhookEndpoints :many
SELECT * FROM webhook_endpoints WHERE account_id = $1 AND environment = $2 ORDER BY created_at, id;

-- name: GetWebhookEndpointInScope :one
SELECT * FROM webhook_endpoints
WHERE id = sqlc.arg(id) AND account_id = ANY(sqlc.arg(account_ids)::uuid[]);

-- name: GetWebhookEndpoint :one
SELECT * FROM webhook_endpoints WHERE id = $1;

-- name: LockWebhookEndpoint :one
SELECT * FROM webhook_endpoints WHERE id = $1 FOR NO KEY UPDATE;

-- name: UpdateWebhookEndpoint :one
UPDATE webhook_endpoints
SET url = $2, description = $3, event_types = $4, enabled = $5, disabled_at = $6, failing_since = $7, updated_at = $8
WHERE id = $1
RETURNING *;

-- name: DeleteWebhookEndpoint :execrows
DELETE FROM webhook_endpoints WHERE id = $1;

-- name: ListEndpointsForEvent :many
SELECT id FROM webhook_endpoints
WHERE account_id = $1 AND environment = $2 AND enabled AND sqlc.arg(type)::text = ANY(event_types);

-- name: CreateWebhookDelivery :one
INSERT INTO webhook_deliveries (event_id, endpoint_id, account_id, environment, created_at)
VALUES ($1, $2, $3, $4, $5)
RETURNING id;

-- name: GetDeliveryForSend :one
SELECT sqlc.embed(d), sqlc.embed(e), sqlc.embed(w)
FROM webhook_deliveries d
JOIN events e ON e.id = d.event_id
JOIN webhook_endpoints w ON w.id = d.endpoint_id
WHERE d.id = $1;

-- name: LockDelivery :one
SELECT * FROM webhook_deliveries WHERE id = $1 FOR UPDATE;

-- name: LockDeliveryOf :one
SELECT * FROM webhook_deliveries WHERE event_id = $1 AND endpoint_id = $2 FOR UPDATE;

-- name: RecordDeliveryAttempt :exec
UPDATE webhook_deliveries
SET status = $2, attempts = $3, last_attempt_at = $4, next_attempt_at = $5, response_status = $6, response_body = $7, error = $8
WHERE id = $1;

-- name: RestartDelivery :exec
UPDATE webhook_deliveries SET status = 'pending', next_attempt_at = NULL, generation = $2 WHERE id = $1;

-- name: FailPendingDeliveries :exec
UPDATE webhook_deliveries SET status = 'failed', next_attempt_at = NULL
WHERE endpoint_id = $1 AND status = 'pending';

-- name: SetEndpointFailing :exec
UPDATE webhook_endpoints SET failing_since = $2 WHERE id = $1;

-- name: DisableEndpoint :exec
UPDATE webhook_endpoints SET enabled = FALSE, disabled_at = $2, updated_at = $2 WHERE id = $1;

-- name: ListWebhookDeliveries :many
SELECT sqlc.embed(d), e.type
FROM webhook_deliveries d
JOIN events e ON e.id = d.event_id
WHERE d.endpoint_id = sqlc.arg(endpoint_id)
  AND (sqlc.narg(before_id)::uuid IS NULL OR (d.created_at, d.id) < (sqlc.narg(before_created_at)::timestamptz, sqlc.narg(before_id)))
ORDER BY d.created_at DESC, d.id DESC
LIMIT sqlc.arg(page_size);

-- name: GetWebhookDeliveryWithType :one
SELECT sqlc.embed(d), e.type
FROM webhook_deliveries d
JOIN events e ON e.id = d.event_id
WHERE d.id = $1;
