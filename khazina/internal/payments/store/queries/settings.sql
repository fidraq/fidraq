-- name: GetAccountSettings :one
SELECT * FROM account_settings WHERE account_id = $1 AND environment = $2;

-- name: SetDefaultCurrency :one
INSERT INTO account_settings (account_id, environment, default_currency)
VALUES (sqlc.arg(account_id), sqlc.arg(environment), sqlc.narg(default_currency))
ON CONFLICT (account_id, environment) DO UPDATE SET default_currency = EXCLUDED.default_currency, updated_at = NOW()
RETURNING *;
