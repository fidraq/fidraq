package dashboard

import (
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments"
	fidraqcontext "github.com/fidraq/fidraq/khazina/internal/pkg/context"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1/authv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

var authlessProcedures = []string{
	authv1connect.AuthServiceStartEmailSignInProcedure,
	authv1connect.AuthServiceVerifyEmailCodeProcedure,
	authv1connect.AuthServiceSignOutProcedure,
}

func NewSessionInterceptor(auth identity.AuthService, origin string) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			if from := rpc.Header(ctx, "Origin"); from != "" && !strings.EqualFold(from, origin) {
				log.Ctx(ctx).Warn().Str("origin", from).Msg("refused a dashboard call from another website")
				return apierr.New(ctx, connect.CodePermissionDenied, reason.DashboardOnly)
			}
			if slices.Contains(authlessProcedures, spec.Procedure) {
				return next(ctx, spec, stream)
			}
			login, err := auth.Authenticate(ctx, Cookie(ctx, SessionCookie))
			if errors.Is(err, identity.ErrNoSession) {
				return apierr.New(ctx, connect.CodeUnauthenticated, reason.SignInAgain)
			}
			if err != nil {
				log.Ctx(ctx).Error().Err(err).Msg("failed to read the dashboard session")
				return apierr.New(ctx, connect.CodeInternal, reason.Internal)
			}
			ctx = fidraqcontext.WithUserID(ctx, login.UserID)
			ctx = fidraqcontext.WithSessionID(ctx, login.SessionID)
			ctx = payments.WithCaller(ctx, payments.User{UserID: login.UserID})
			return next(ctx, spec, stream)
		}
	}
}
