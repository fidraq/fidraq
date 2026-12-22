package authv1

import (
	"context"
	"errors"
	"strconv"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/rs/zerolog/log"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard"
	authpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1/authv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/ratelimit"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

const trackedIPs = 100_000

type service struct {
	auth  identity.AuthService
	perIP *ratelimit.Limiter
}

func New(auth identity.AuthService, emailsPerMinute int, now func() time.Time) authv1connect.AuthServiceHandler {
	return &service{auth: auth, perIP: ratelimit.New(emailsPerMinute, trackedIPs, now)}
}

func (s *service) StartEmailSignIn(ctx context.Context, r *authpbv1.StartEmailSignInRequest) (*authpbv1.StartEmailSignInResponse, error) {
	ip, err := rpc.PeerIP(ctx)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	if !s.perIP.Allow(ratelimit.IPKey(ip)) {
		log.Ctx(ctx).Info().Msg("refused a sign-in email over the per-IP limit")
		return nil, apierr.New(ctx, connect.CodeResourceExhausted, reason.RateLimited)
	}
	started, err := s.auth.StartEmailSignIn(ctx, r.Email, dashboard.Cookie(ctx, dashboard.SignInCookie))
	var notInvited identity.ErrNotInvited
	switch {
	case errors.As(err, &notInvited):
		log.Ctx(ctx).Info().Msg("refused a sign-in email to an address not on SIGN_IN_ALLOWED_EMAILS")
		return nil, apierr.New(ctx, connect.CodePermissionDenied, reason.SignInNotInvited, reason.Params{"contact": notInvited.Contact})
	case errors.Is(err, identity.ErrTooManyEmails):
		log.Ctx(ctx).Info().Msg("refused a sign-in email over the per-address limit")
		return nil, apierr.New(ctx, connect.CodeResourceExhausted, reason.SignInEmailsExhausted)
	case err != nil:
		log.Ctx(ctx).Error().Err(err).Msg("failed to start an email sign-in")
		return nil, apierr.New(ctx, connect.CodeInternal, reason.Internal)
	}
	dashboard.SetCookie(ctx, dashboard.SignInCookie, started.BrowserSecret, started.ExpiresAt)
	return &authpbv1.StartEmailSignInResponse{ResendTime: timestamppb.New(started.ResendAt), ExpireTime: timestamppb.New(started.ExpiresAt)}, nil
}

func (s *service) VerifyEmailCode(ctx context.Context, r *authpbv1.VerifyEmailCodeRequest) (*authpbv1.VerifyEmailCodeResponse, error) {
	ip, err := rpc.PeerIP(ctx)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	signedIn, err := s.auth.VerifyEmailCode(ctx, ratelimit.Network(ip), dashboard.Cookie(ctx, dashboard.SignInCookie), r.Code, dashboard.Cookie(ctx, dashboard.SessionCookie))
	var wrong identity.ErrCodeWrong
	switch {
	case errors.As(err, &wrong):
		if wrong.TriesLeft == 0 {
			return nil, apierr.New(ctx, connect.CodeFailedPrecondition, reason.SignInCodeExpired)
		}
		return nil, apierr.New(ctx, connect.CodeInvalidArgument, reason.SignInCodeWrong, reason.Params{"tries_left": strconv.Itoa(wrong.TriesLeft)})
	case errors.Is(err, identity.ErrSignInExpired):
		return nil, apierr.New(ctx, connect.CodeFailedPrecondition, reason.SignInCodeExpired)
	case errors.Is(err, identity.ErrTooManyWrongCodes):
		log.Ctx(ctx).Info().Msg("refused a sign-in code over the per-network limit")
		return nil, apierr.New(ctx, connect.CodeResourceExhausted, reason.SignInCodesPaused)
	case err != nil:
		log.Ctx(ctx).Error().Err(err).Msg("failed to verify a sign-in code")
		return nil, apierr.New(ctx, connect.CodeInternal, reason.Internal)
	}
	dashboard.ClearCookie(ctx, dashboard.SignInCookie)
	dashboard.SetCookie(ctx, dashboard.SessionCookie, signedIn.SessionSecret, signedIn.ExpiresAt)
	return &authpbv1.VerifyEmailCodeResponse{}, nil
}

func (s *service) SignOut(ctx context.Context, _ *authpbv1.SignOutRequest) (*authpbv1.SignOutResponse, error) {
	if err := s.auth.SignOut(ctx, dashboard.Cookie(ctx, dashboard.SessionCookie)); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to sign out")
		return nil, apierr.New(ctx, connect.CodeInternal, reason.Internal)
	}
	dashboard.ClearCookie(ctx, dashboard.SessionCookie)
	return &authpbv1.SignOutResponse{}, nil
}
