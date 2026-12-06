package dashboard

import (
	"context"
	"slices"

	"connectrpc.com/connect/v2"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	fidraqcontext "github.com/fidraq/fidraq/khazina/internal/pkg/context"
	"github.com/fidraq/fidraq/khazina/internal/pkg/jwt"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1/authv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

var authlessProcedures = []string{
	authv1connect.AuthServiceInitiateAuthProcedure,
	authv1connect.AuthServiceCompleteAuthProcedure,
	authv1connect.AuthServiceRefreshTokenProcedure,
}

func NewAuthTokenInterceptor(v *jwt.Verifier) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			if slices.Contains(authlessProcedures, spec.Procedure) {
				return next(ctx, spec, stream)
			}
			login, err := rpc.LoginFrom(ctx, v)
			if err != nil {
				log.Ctx(ctx).Info().Err(err).Msg("refused a dashboard call without a valid login")
				return apierr.New(ctx, connect.CodeUnauthenticated, reason.SignInAgain)
			}
			ctx = fidraqcontext.WithUserID(ctx, login.UserID)
			ctx = fidraqcontext.WithSessionID(ctx, login.SessionID)
			ctx = payments.WithCaller(ctx, payments.User{UserID: login.UserID})
			return next(ctx, spec, stream)
		}
	}
}
