package workspacev1

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	fidraqcontext "github.com/fidraq/fidraq/khazina/internal/pkg/context"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	workspacepbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1/workspacev1connect"
)

type service struct {
	organizations identity.OrganizationService
}

func New(organizations identity.OrganizationService) workspacev1connect.WorkspaceServiceHandler {
	return &service{organizations: organizations}
}

func (s *service) GetWorkspace(ctx context.Context, _ *workspacepbv1.GetWorkspaceRequest) (*workspacepbv1.Workspace, error) {
	userID, err := fidraqcontext.UserID(ctx)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to get user id from context")
		return nil, apierr.New(ctx, connect.CodeUnauthenticated, reason.SignInAgain)
	}

	resp, err := s.organizations.ListForUser(ctx, identity.ListOrganizationsForUserRequest{UserID: userID})
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to list organizations")
		return nil, apierr.New(ctx, connect.CodeInternal, reason.Internal)
	}

	organizations := make([]*workspacepbv1.Organization, len(resp.Organizations))
	for i, organization := range resp.Organizations {
		organizations[i] = mapOrganization(organization)
	}

	return &workspacepbv1.Workspace{
		Organizations: organizations,
		User:          &workspacepbv1.User{DisplayName: resp.User.Name, Email: resp.User.Email},
	}, nil
}
