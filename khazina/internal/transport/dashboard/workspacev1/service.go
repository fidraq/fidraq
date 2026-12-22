package workspacev1

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	fidraqcontext "github.com/fidraq/fidraq/khazina/internal/pkg/context"
	"github.com/fidraq/fidraq/khazina/internal/pkg/idempotency"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	workspacepbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1/workspacev1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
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

func (s *service) CreateOrganization(ctx context.Context, r *workspacepbv1.CreateOrganizationRequest) (*workspacepbv1.Organization, error) {
	userID, err := fidraqcontext.UserID(ctx)
	if err != nil {
		return nil, apierr.New(ctx, connect.CodeUnauthenticated, reason.SignInAgain)
	}
	key, ok := idempotency.Key(r.IdempotencyKey)
	if !ok {
		return nil, apierr.New(ctx, connect.CodeInvalidArgument, reason.IdempotencyKeyInvalid)
	}
	id, err := s.organizations.Create(ctx, identity.CreateOrganizationRequest{UserID: userID, Name: r.DisplayName, AccountName: r.AccountDisplayName, IdempotencyKey: key})
	switch {
	case errors.Is(err, identity.ErrTooManyOrganizations):
		return nil, apierr.New(ctx, connect.CodeResourceExhausted, reason.OrganizationsExhausted)
	case errors.Is(err, identity.ErrKeyReused):
		return nil, apierr.New(ctx, connect.CodeAlreadyExists, reason.IdempotencyKeyReused)
	case err != nil:
		return nil, apierr.From(ctx, err)
	}

	return s.organization(ctx, userID, id)
}

func (s *service) UpdateOrganization(ctx context.Context, r *workspacepbv1.UpdateOrganizationRequest) (*workspacepbv1.Organization, error) {
	userID, err := fidraqcontext.UserID(ctx)
	if err != nil {
		return nil, apierr.New(ctx, connect.CodeUnauthenticated, reason.SignInAgain)
	}
	id, err := rpc.Decode(ctx, publicid.Org, r.OrganizationId)
	if err != nil {
		return nil, err
	}
	var set []string
	if r.GetOrganization().GetDisplayName() != "" {
		set = append(set, "display_name")
	}
	fields, err := rpc.Mask(ctx, r.GetUpdateMask(), []string{"display_name"}, set)
	if err != nil {
		return nil, err
	}
	if fields["display_name"] {
		err := s.organizations.Rename(ctx, identity.RenameOrganizationRequest{UserID: userID, OrganizationID: id, Name: r.GetOrganization().GetDisplayName()})
		switch {
		case errors.Is(err, identity.ErrOrganizationNotFound):
			return nil, apierr.New(ctx, connect.CodeNotFound, reason.NotFound)
		case errors.Is(err, identity.ErrNotAllowed):
			return nil, apierr.New(ctx, connect.CodePermissionDenied, reason.PermissionDenied)
		case err != nil:
			return nil, apierr.From(ctx, err)
		}
	}
	return s.organization(ctx, userID, id)
}

func (s *service) UpdateAccount(ctx context.Context, r *workspacepbv1.UpdateAccountRequest) (*workspacepbv1.Account, error) {
	userID, err := fidraqcontext.UserID(ctx)
	if err != nil {
		return nil, apierr.New(ctx, connect.CodeUnauthenticated, reason.SignInAgain)
	}
	id, err := rpc.Decode(ctx, publicid.Account, r.AccountId)
	if err != nil {
		return nil, err
	}
	var set []string
	if r.GetAccount().GetDisplayName() != "" {
		set = append(set, "display_name")
	}
	fields, err := rpc.Mask(ctx, r.GetUpdateMask(), []string{"display_name"}, set)
	if err != nil {
		return nil, err
	}
	if fields["display_name"] {
		err := s.organizations.RenameAccount(ctx, identity.RenameAccountRequest{UserID: userID, AccountID: id, Name: r.GetAccount().GetDisplayName()})
		switch {
		case errors.Is(err, identity.ErrAccountNotFound):
			return nil, apierr.New(ctx, connect.CodeNotFound, reason.NotFound)
		case errors.Is(err, identity.ErrNotAllowed):
			return nil, apierr.New(ctx, connect.CodePermissionDenied, reason.PermissionDenied)
		case err != nil:
			return nil, apierr.From(ctx, err)
		}
	}
	return s.account(ctx, userID, id)
}

func (s *service) account(ctx context.Context, userID, id uuid.UUID) (*workspacepbv1.Account, error) {
	resp, err := s.organizations.ListForUser(ctx, identity.ListOrganizationsForUserRequest{UserID: userID})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	for _, organization := range resp.Organizations {
		for _, account := range mapOrganization(organization).Accounts {
			if account.Id == publicid.Encode(publicid.Account, id) {
				return account, nil
			}
		}
	}
	return nil, apierr.New(ctx, connect.CodeNotFound, reason.NotFound)
}

func (s *service) organization(ctx context.Context, userID, id uuid.UUID) (*workspacepbv1.Organization, error) {
	resp, err := s.organizations.ListForUser(ctx, identity.ListOrganizationsForUserRequest{UserID: userID})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	for _, organization := range resp.Organizations {
		if organization.ID == id {
			return mapOrganization(organization), nil
		}
	}
	return nil, apierr.New(ctx, connect.CodeNotFound, reason.NotFound)
}

func (s *service) UpdateUser(ctx context.Context, r *workspacepbv1.UpdateUserRequest) (*workspacepbv1.User, error) {
	userID, err := fidraqcontext.UserID(ctx)
	if err != nil {
		return nil, apierr.New(ctx, connect.CodeUnauthenticated, reason.SignInAgain)
	}
	var set []string
	if r.GetUser().GetDisplayName() != "" {
		set = append(set, "display_name")
	}
	fields, err := rpc.Mask(ctx, r.GetUpdateMask(), []string{"display_name"}, set)
	if err != nil {
		return nil, err
	}
	if fields["display_name"] {
		if _, err := s.organizations.SetUserName(ctx, userID, r.GetUser().GetDisplayName()); err != nil {
			return nil, apierr.From(ctx, err)
		}
	}
	resp, err := s.organizations.ListForUser(ctx, identity.ListOrganizationsForUserRequest{UserID: userID})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return &workspacepbv1.User{DisplayName: resp.User.Name, Email: resp.User.Email}, nil
}
