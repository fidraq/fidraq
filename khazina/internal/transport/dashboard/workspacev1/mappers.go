package workspacev1

import (
	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	workspacepbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1"
)

func mapOrganization(organization identity.Organization) *workspacepbv1.Organization {
	accounts := make([]*workspacepbv1.Account, len(organization.Accounts))
	for i, account := range organization.Accounts {
		accounts[i] = &workspacepbv1.Account{
			Id:          publicid.Encode(publicid.Account, account.ID),
			DisplayName: account.Name,
		}
	}

	return &workspacepbv1.Organization{
		Id:          publicid.Encode(publicid.Org, organization.ID),
		DisplayName: organization.Name,
		Role:        mapRole(organization.Role),
		Accounts:    accounts,
	}
}

func mapRole(role store.OrganizationRole) workspacepbv1.Organization_Role {
	switch role {
	case store.OrganizationRoleOwner:
		return workspacepbv1.Organization_ROLE_OWNER
	case store.OrganizationRoleAdmin:
		return workspacepbv1.Organization_ROLE_ADMIN
	case store.OrganizationRoleMember:
		return workspacepbv1.Organization_ROLE_MEMBER
	default:
		return workspacepbv1.Organization_ROLE_UNSPECIFIED
	}
}
