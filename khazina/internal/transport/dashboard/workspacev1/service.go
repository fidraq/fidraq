package workspacev1

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	fidraqcontext "github.com/fidraq/fidraq/khazina/internal/pkg/context"
	workspacepbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1/workspacepbv1connect"
)

var errInternal = errors.New("internal server error")

type service struct {
	organizations identity.OrganizationService
}

func New(organizations identity.OrganizationService) workspacepbv1connect.WorkspaceServiceHandler {
	return &service{organizations: organizations}
}

func (s *service) GetWorkspace(ctx context.Context, r *connect.Request[workspacepbv1.GetWorkspaceRequest]) (*connect.Response[workspacepbv1.GetWorkspaceResponse], error) {
	userID, err := fidraqcontext.UserID(ctx)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to get user id from context")
		return nil, connect.NewError(connect.CodeUnauthenticated, nil)
	}

	resp, err := s.organizations.ListForUser(ctx, identity.ListOrganizationsForUserRequest{UserID: userID})
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to list organizations")
		return nil, connect.NewError(connect.CodeInternal, errInternal)
	}

	organizations := make([]*workspacepbv1.Organization, len(resp.Organizations))
	for i, organization := range resp.Organizations {
		organizations[i] = mapOrganization(organization)
	}

	return connect.NewResponse(&workspacepbv1.GetWorkspaceResponse{Organizations: organizations}), nil
}
