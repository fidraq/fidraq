-- name: StartGatewayRequest :one
INSERT INTO gateway_requests (
  account_id, environment, gateway_id, payment_intent_id, payment_attempt_id,
  method, url, request_headers, request_body
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9
)
RETURNING id;

-- name: FinishGatewayRequest :exec
UPDATE gateway_requests
SET http_status = $2, response_headers = $3, response_body = $4, error = $5, finished_at = NOW()
WHERE id = $1;

-- name: ListGatewayRequestsForPaymentIntent :many
SELECT * FROM gateway_requests
WHERE payment_intent_id = sqlc.arg(payment_intent_id)
  AND (sqlc.narg(before_id)::uuid IS NULL OR (started_at, id) < (sqlc.narg(before_started_at)::timestamptz, sqlc.narg(before_id)))
ORDER BY started_at DESC, id DESC
LIMIT sqlc.arg(page_size);

-- name: ListGatewayRequestsForGateway :many
SELECT * FROM gateway_requests
WHERE gateway_id = sqlc.arg(gateway_id)
  AND (sqlc.narg(before_id)::uuid IS NULL OR (started_at, id) < (sqlc.narg(before_started_at)::timestamptz, sqlc.narg(before_id)))
ORDER BY started_at DESC, id DESC
LIMIT sqlc.arg(page_size);
