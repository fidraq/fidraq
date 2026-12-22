-- name: LockForSignIn :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(key)::text, 0));

-- name: CountSignInEmails :one
SELECT COUNT(*) FROM sign_in_emails
WHERE email = $1 AND created_at > sqlc.arg(since);

-- name: AddSignInEmail :exec
INSERT INTO sign_in_emails (email, created_at) VALUES ($1, $2);

-- name: CountWrongCodesFromNetwork :one
SELECT COUNT(*) FROM sign_in_wrong_codes
WHERE network = $1 AND created_at > sqlc.arg(since);

-- name: AddWrongCode :exec
INSERT INTO sign_in_wrong_codes (network, created_at) VALUES ($1, $2);

-- name: DeleteEmailSignInByBrowser :exec
DELETE FROM email_sign_ins WHERE browser_hash = $1;

-- name: CreateEmailSignIn :exec
INSERT INTO email_sign_ins (browser_hash, email, code_hash, expires_at, created_at)
VALUES ($1, $2, $3, $4, $5);

-- name: FindEmailSignIn :one
SELECT * FROM email_sign_ins
WHERE browser_hash = $1 AND expires_at > sqlc.arg(now);

-- name: LockEmailSignIn :one
SELECT * FROM email_sign_ins
WHERE id = $1 AND expires_at > sqlc.arg(now)
FOR UPDATE;

-- name: SetWrongCodes :exec
UPDATE email_sign_ins SET wrong_codes = $2 WHERE id = $1;

-- name: DeleteEmailSignIn :exec
DELETE FROM email_sign_ins WHERE id = $1;

-- name: DeleteExpiredSignIns :execrows
DELETE FROM email_sign_ins WHERE expires_at <= $1;

-- name: DeleteOldSignInEmails :execrows
DELETE FROM sign_in_emails WHERE created_at <= $1;

-- name: DeleteOldWrongCodes :execrows
DELETE FROM sign_in_wrong_codes WHERE created_at <= $1;
