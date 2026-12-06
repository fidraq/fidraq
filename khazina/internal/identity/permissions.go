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
)

var rolePermissions = map[store.OrganizationRole][]Permission{
	store.OrganizationRoleOwner:  {ViewPayments, ManagePayments, ManageGateways, ManageDomains, ViewGatewayRequests},
	store.OrganizationRoleAdmin:  {ViewPayments, ManagePayments, ManageGateways, ManageDomains, ViewGatewayRequests},
	store.OrganizationRoleMember: {ViewPayments, ManagePayments},
}

type Scope struct {
	roles map[uuid.UUID]store.OrganizationRole
}

func (s Scope) AccountIDs(p Permission) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(s.roles))
	for id := range s.roles {
		if s.Can(id, p) {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return ids
}

func (s Scope) Has(accountID uuid.UUID) bool {
	_, ok := s.roles[accountID]
	return ok
}

func (s Scope) Can(accountID uuid.UUID, p Permission) bool {
	role, ok := s.roles[accountID]
	return ok && slices.Contains(rolePermissions[role], p)
}
