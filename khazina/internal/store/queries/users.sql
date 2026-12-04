-- name: UpsertUserByEmail :one
WITH upserted AS (
  INSERT INTO users (name, email)
  VALUES ($1, $2)
  ON CONFLICT (email) DO UPDATE SET email = users.email
  RETURNING *
)
SELECT
  upserted.*,
  NOT EXISTS (
    SELECT 1 FROM organization_members m WHERE m.user_id = upserted.id
  ) AS needs_default_organization
FROM upserted;
