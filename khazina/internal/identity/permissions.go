package identity

import (
	"slices"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/identity/store"
)

type Permission int

const (
	ViewPayments Permission = iota + 1
	ManagePayments
	ManageGateways
	ManageDomains
	ViewGatewayRequests
	ManageWebhooks
)

var rolePermissions = map[store.OrganizationRole][]Permission{
	store.OrganizationRoleOwner:  {ViewPayments, ManagePayments, ManageGateways, ManageDomains, ViewGatewayRequests, ManageWebhooks},
	store.OrganizationRoleAdmin:  {ViewPayments, ManagePayments, ManageGateways, ManageDomains, ViewGatewayRequests, ManageWebhooks},
	store.OrganizationRoleMember: {ViewPayments, ManagePayments},
}

var keyPermissions = []Permission{ViewPayments, ManagePayments, ManageDomains}

type Scope struct {
	grants map[uuid.UUID][]Permission
}

func KeyScope(accountID uuid.UUID) Scope {
	return Scope{grants: map[uuid.UUID][]Permission{accountID: keyPermissions}}
}

func (s Scope) AccountIDs(p Permission) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(s.grants))
	for id := range s.grants {
		if s.Can(id, p) {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return ids
}

func (s Scope) Has(accountID uuid.UUID) bool {
	_, ok := s.grants[accountID]
	return ok
}

func (s Scope) Can(accountID uuid.UUID, p Permission) bool {
	return slices.Contains(s.grants[accountID], p)
}

func RolesWith(p Permission) []store.OrganizationRole {
	var roles []store.OrganizationRole
	for _, role := range store.AllOrganizationRoleValues() {
		if slices.Contains(rolePermissions[role], p) {
			roles = append(roles, role)
		}
	}
	return roles
}
