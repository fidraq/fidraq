package workspacev1

import (
	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/store"
	workspacepbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1"
)

func mapOrganization(organization identity.Organization) *workspacepbv1.Organization {
	projects := make([]*workspacepbv1.Project, len(organization.Accounts))
	for i, account := range organization.Accounts {
		projects[i] = &workspacepbv1.Project{
			Id:          account.ID.String(),
			Name:        account.Name,
			Environment: workspacepbv1.Project_ENVIRONMENT_UNSPECIFIED,
		}
	}

	return &workspacepbv1.Organization{
		Id:       organization.ID.String(),
		Name:     organization.Name,
		Role:     mapRole(organization.Role),
		Projects: projects,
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
