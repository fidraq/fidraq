-- name: CreateEvent :one
INSERT INTO events (id, account_id, environment, type, data, created_at)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetEventInScope :one
SELECT * FROM events
WHERE id = sqlc.arg(id)
  AND account_id = sqlc.arg(account_id)
  AND environment = sqlc.arg(environment);

-- name: SnapshotXmin :one
SELECT pg_snapshot_xmin(pg_current_snapshot())::xid8;

-- name: ListEventsAfter :many
SELECT * FROM events
WHERE account_id = sqlc.arg(account_id)
  AND environment = sqlc.arg(environment)
  AND (xact_id, seq) > (sqlc.arg(after_xact_id)::xid8, sqlc.arg(after_seq)::bigint)
  AND xact_id < sqlc.arg(xmin)::xid8
ORDER BY xact_id, seq
LIMIT sqlc.arg(page_size);

-- name: DeleteEventsBefore :execrows
DELETE FROM events WHERE created_at < sqlc.arg(before);
