-- name: CreateOrganization :one
INSERT INTO organizations (name)
VALUES ($1)
RETURNING *;

-- name: AddOrganizationMember :exec
INSERT INTO organization_members (organization_id, user_id, role)
VALUES ($1, $2, $3);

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
