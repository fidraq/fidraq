-- name: CreateOrganizationWithOwner :one
WITH organization AS (
  INSERT INTO organizations (name)
  VALUES (sqlc.arg(name))
  RETURNING id
)
INSERT INTO organization_members (organization_id, user_id, role)
SELECT organization.id, sqlc.arg(user_id), 'owner'
FROM organization
RETURNING organization_id;

-- name: ListOrganizationsWithAccountsForUser :many
SELECT
  o.id AS organization_id,
  o.name AS organization_name,
  m.role,
  a.id AS account_id,
  a.name AS account_name
FROM organizations o
JOIN organization_members m ON m.organization_id = o.id AND m.user_id = $1
LEFT JOIN accounts a ON a.organization_id = o.id AND a.deleted_at IS NULL
WHERE o.deleted_at IS NULL
ORDER BY o.created_at, a.created_at;
