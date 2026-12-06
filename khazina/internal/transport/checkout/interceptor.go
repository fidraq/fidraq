package checkout

import (
	"context"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/checkout/v1/checkoutv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/ratelimit"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

const trackedKeys = 100_000

var limited = []string{
	checkoutv1connect.CheckoutServiceGetCheckoutProcedure,
	checkoutv1connect.CheckoutServiceCreateAttemptProcedure,
	checkoutv1connect.CheckoutServicePrepareMethodProcedure,
	checkoutv1connect.CheckoutServiceContinueAttemptProcedure,
}

func customerInterceptor(sessions payments.CheckoutSessionService) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			token, ok := rpc.Bearer(ctx)
			if !ok || !strings.HasPrefix(token, string(publicid.Session)) {
				return apierr.New(ctx, connect.CodeUnauthenticated, reason.SessionTokenRequired)
			}
			sessionID, ok := sessions.Authenticate(token)
			if !ok {
				return apierr.New(ctx, connect.CodeUnauthenticated, reason.SessionTokenInvalid)
			}
			origin := rpc.Header(ctx, "Origin")
			return next(payments.WithCaller(ctx, payments.Customer{SessionID: sessionID, Origin: origin}), spec, stream)
		}
	}
}

type Limits struct {
	perIP      *ratelimit.Limiter
	perSession *ratelimit.Limiter
}

func NewLimits(perMinute int, now func() time.Time) Limits {
	return Limits{perIP: ratelimit.New(perMinute, trackedKeys, now), perSession: ratelimit.New(perMinute, trackedKeys, now)}
}

func (l Limits) interceptor() connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			if !slices.Contains(limited, spec.Procedure) {
				return next(ctx, spec, stream)
			}
			ip, err := rpc.PeerIP(ctx)
			if err != nil {
				return apierr.From(ctx, err)
			}
			caller, err := payments.CallerFrom(ctx)
			if err != nil {
				return apierr.From(ctx, err)
			}
			customer, ok := caller.(payments.Customer)
			if !ok {
				return apierr.From(ctx, payments.ErrUnauthenticated)
			}
			if !ratelimit.Allow(
				ratelimit.Check{Limiter: l.perSession, Key: customer.SessionID.String()},
				ratelimit.Check{Limiter: l.perIP, Key: ratelimit.IPKey(ip)},
			) {
				log.Ctx(ctx).Info().Str("procedure", spec.Procedure).Msg("refused a checkout call over its rate limit")
				return apierr.New(ctx, connect.CodeResourceExhausted, reason.RateLimited)
			}
			return next(ctx, spec, stream)
		}
	}
}
