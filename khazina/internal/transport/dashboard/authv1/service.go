package authv1

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	fidraqcontext "github.com/fidraq/fidraq/khazina/internal/pkg/context"
	authpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1/authpbv1connect"
)

var errInternal = errors.New("internal server error")

type service struct {
	auth identity.AuthService
}

func New(auth identity.AuthService) authpbv1connect.AuthServiceHandler {
	return &service{
		auth: auth,
	}
}

func (s *service) InitiateAuth(ctx context.Context, r *connect.Request[authpbv1.InitiateAuthRequest]) (*connect.Response[authpbv1.InitiateAuthResponse], error) {
	_, err := s.auth.InitiateAuth(ctx, identity.InitiateAuthRequest{
		Email: r.Msg.Email,
	})
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to call InitiateAuth")
		return nil, connect.NewError(connect.CodeInternal, errInternal)
	}

	return &connect.Response[authpbv1.InitiateAuthResponse]{
		Msg: &authpbv1.InitiateAuthResponse{},
	}, nil
}

func (s *service) CompleteAuth(ctx context.Context, r *connect.Request[authpbv1.CompleteAuthRequest]) (*connect.Response[authpbv1.CompleteAuthResponse], error) {
	resp, err := s.auth.CompleteAuth(ctx, identity.CompleteAuthRequest{
		Token: r.Msg.Token,
	})
	if err != nil {
		if errors.Is(err, identity.ErrAuthIntentTokenInvalid) {
			log.Ctx(ctx).Info().Msg("invalid auth token attempt")
			return nil, connect.NewError(connect.CodeInvalidArgument, nil)
		}

		log.Ctx(ctx).Error().Err(err).Msg("failed to call CompleteAuth")
		return nil, connect.NewError(connect.CodeInternal, errInternal)
	}

	return &connect.Response[authpbv1.CompleteAuthResponse]{
		Msg: &authpbv1.CompleteAuthResponse{
			AccessToken:  resp.AccessToken,
			RefreshToken: resp.RefreshToken,
		},
	}, nil
}

func (s *service) RefreshToken(ctx context.Context, r *connect.Request[authpbv1.RefreshTokenRequest]) (*connect.Response[authpbv1.RefreshTokenResponse], error) {
	resp, err := s.auth.RefreshToken(ctx, identity.RefreshTokenRequest{
		Token: r.Msg.RefreshToken,
	})
	if err != nil {
		if errors.Is(err, identity.ErrSessionExpired) {
			log.Ctx(ctx).Info().Msg("token is expired")
			return nil, connect.NewError(connect.CodeUnauthenticated, nil)
		}
		if errors.Is(err, identity.ErrSessionRevoked) {
			log.Ctx(ctx).Info().Msg("token is revoked")
			return nil, connect.NewError(connect.CodeUnauthenticated, nil)
		}
		if errors.Is(err, identity.ErrInvalidArgument) {
			log.Ctx(ctx).Info().Msg("invalid argument")
			return nil, connect.NewError(connect.CodeInvalidArgument, nil)
		}

		log.Ctx(ctx).Error().Err(err).Msg("failed to call RefreshToken")
		return nil, connect.NewError(connect.CodeInternal, errInternal)
	}

	return &connect.Response[authpbv1.RefreshTokenResponse]{
		Msg: &authpbv1.RefreshTokenResponse{
			AccessToken:  resp.AccessToken,
			RefreshToken: resp.RefreshToken,
		},
	}, nil
}

func (s *service) Logout(ctx context.Context, r *connect.Request[authpbv1.LogoutRequest]) (*connect.Response[authpbv1.LogoutResponse], error) {
	sessionID, err := fidraqcontext.SessionID(ctx)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to get session id from context")
		return nil, connect.NewError(connect.CodeUnauthenticated, nil)
	}

	userID, err := fidraqcontext.UserID(ctx)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to get user id from context")
		return nil, connect.NewError(connect.CodeUnauthenticated, nil)
	}

	_, err = s.auth.Logout(ctx, identity.LogoutRequest{
		SessionID: sessionID,
		UserID:    userID,
	})
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to call Logout")
		return nil, connect.NewError(connect.CodeInternal, errInternal)
	}

	return &connect.Response[authpbv1.LogoutResponse]{
		Msg: &authpbv1.LogoutResponse{},
	}, nil
}
