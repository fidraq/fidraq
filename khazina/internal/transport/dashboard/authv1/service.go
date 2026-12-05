package authv1

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	fidraqcontext "github.com/fidraq/fidraq/khazina/internal/pkg/context"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	authpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1/authv1connect"
)

type service struct {
	auth identity.AuthService
}

func New(auth identity.AuthService) authv1connect.AuthServiceHandler {
	return &service{auth: auth}
}

func (s *service) InitiateAuth(ctx context.Context, r *authpbv1.InitiateAuthRequest) (*authpbv1.InitiateAuthResponse, error) {
	if _, err := s.auth.InitiateAuth(ctx, identity.InitiateAuthRequest{Email: r.Email}); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to call InitiateAuth")
		return nil, apierr.New(ctx, connect.CodeInternal, reason.Internal)
	}
	return &authpbv1.InitiateAuthResponse{}, nil
}

func (s *service) CompleteAuth(ctx context.Context, r *authpbv1.CompleteAuthRequest) (*authpbv1.CompleteAuthResponse, error) {
	resp, err := s.auth.CompleteAuth(ctx, identity.CompleteAuthRequest{Token: r.Token})
	if err != nil {
		if errors.Is(err, identity.ErrAuthIntentTokenInvalid) {
			log.Ctx(ctx).Info().Msg("invalid auth token attempt")
			return nil, apierr.New(ctx, connect.CodeInvalidArgument, reason.SignInLinkInvalid)
		}
		log.Ctx(ctx).Error().Err(err).Msg("failed to call CompleteAuth")
		return nil, apierr.New(ctx, connect.CodeInternal, reason.Internal)
	}
	return &authpbv1.CompleteAuthResponse{AccessToken: resp.AccessToken, RefreshToken: resp.RefreshToken}, nil
}

func (s *service) RefreshToken(ctx context.Context, r *authpbv1.RefreshTokenRequest) (*authpbv1.RefreshTokenResponse, error) {
	resp, err := s.auth.RefreshToken(ctx, identity.RefreshTokenRequest{Token: r.RefreshToken})
	if err != nil {
		switch {
		case errors.Is(err, identity.ErrSessionExpired):
			log.Ctx(ctx).Info().Msg("token is expired")
			return nil, apierr.New(ctx, connect.CodeUnauthenticated, reason.LoginExpired)
		case errors.Is(err, identity.ErrSessionRevoked):
			log.Ctx(ctx).Info().Msg("token is revoked")
			return nil, apierr.New(ctx, connect.CodeUnauthenticated, reason.SignedOut)
		case errors.Is(err, identity.ErrInvalidArgument):
			log.Ctx(ctx).Info().Msg("invalid argument")
			return nil, apierr.New(ctx, connect.CodeInvalidArgument, reason.RefreshTokenInvalid)
		}
		log.Ctx(ctx).Error().Err(err).Msg("failed to call RefreshToken")
		return nil, apierr.New(ctx, connect.CodeInternal, reason.Internal)
	}
	return &authpbv1.RefreshTokenResponse{AccessToken: resp.AccessToken, RefreshToken: resp.RefreshToken}, nil
}

func (s *service) Logout(ctx context.Context, _ *authpbv1.LogoutRequest) (*authpbv1.LogoutResponse, error) {
	sessionID, err := fidraqcontext.SessionID(ctx)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to get session id from context")
		return nil, apierr.New(ctx, connect.CodeUnauthenticated, reason.SignInAgain)
	}
	userID, err := fidraqcontext.UserID(ctx)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to get user id from context")
		return nil, apierr.New(ctx, connect.CodeUnauthenticated, reason.SignInAgain)
	}
	if _, err := s.auth.Logout(ctx, identity.LogoutRequest{SessionID: sessionID, UserID: userID}); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to call Logout")
		return nil, apierr.New(ctx, connect.CodeInternal, reason.Internal)
	}
	return &authpbv1.LogoutResponse{}, nil
}
