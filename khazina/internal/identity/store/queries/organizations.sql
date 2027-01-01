-- name: CreateOrganization :one
INSERT INTO organizations (name, created_by, idempotency_key, request_hash, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $5)
RETURNING *;

-- name: FindOrganizationByIdempotencyKey :one
SELECT id, request_hash FROM organizations WHERE created_by = $1 AND idempotency_key = $2;

-- name: CountOwnedOrganizations :one
SELECT COUNT(*) FROM organization_members m
JOIN organizations o ON o.id = m.organization_id
WHERE m.user_id = $1 AND m.role = 'owner' AND o.deleted_at IS NULL;

-- name: AddOrganizationMember :exec
INSERT INTO organization_members (organization_id, user_id, role, created_at)
VALUES ($1, $2, $3, $4);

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

-- name: GetOrganizationRole :one
SELECT m.role FROM organization_members m
JOIN organizations o ON o.id = m.organization_id
WHERE m.organization_id = $1 AND m.user_id = $2 AND o.deleted_at IS NULL;

-- name: RenameOrganization :exec
UPDATE organizations SET name = $2, updated_at = $3 WHERE id = $1;
