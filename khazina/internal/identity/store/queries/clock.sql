-- name: Now :one
SELECT NOW()::timestamptz;

-- name: NowAfterLocking :one
SELECT clock_timestamp()::timestamptz;
