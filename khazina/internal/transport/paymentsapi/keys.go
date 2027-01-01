package paymentsapi

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	"github.com/fidraq/fidraq/khazina/internal/transport/ratelimit"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

const trackedKeys = 100_000

type KeyAuthenticator interface {
	Authenticate(ctx context.Context, secret string) (identity.APIKeyCaller, error)
}

type KeyLimits struct {
	perKey   *ratelimit.Limiter
	failures *ratelimit.Limiter
}

func NewKeyLimits(callsPerMinute, failuresPerMinute int, now func() time.Time) KeyLimits {
	return KeyLimits{perKey: ratelimit.New(callsPerMinute, trackedKeys, now), failures: ratelimit.New(failuresPerMinute, trackedKeys, now)}
}

func Keys(keys KeyAuthenticator, limits KeyLimits) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			secret, ok := rpc.SecretKey(ctx)
			if ok && strings.HasPrefix(secret, identity.PublishableKeyMark) {
				return apierr.New(ctx, connect.CodeUnauthenticated, reason.PublishableKeyNotAllowed)
			}
			if !ok || !strings.HasPrefix(secret, "sk_") {
				return apierr.New(ctx, connect.CodeUnauthenticated, reason.APIKeyRequired)
			}
			key, err := keys.Authenticate(ctx, secret)
			if errors.Is(err, identity.ErrAPIKeyInvalid) {
				return refused(ctx, limits)
			}
			if err != nil {
				return apierr.From(ctx, err)
			}
			keyID := publicid.Encode(publicid.APIKey, key.ID)
			log.Ctx(ctx).UpdateContext(func(c zerolog.Context) zerolog.Context { return c.Str("api_key_id", keyID) })
			if !limits.perKey.Allow(key.ID.String()) {
				log.Ctx(ctx).Info().Msg("refused an API key over its rate limit")
				return apierr.New(ctx, connect.CodeResourceExhausted, reason.RateLimited)
			}
			env, err := rpc.PaymentsEnvironment(key.Environment)
			if err != nil {
				return apierr.From(ctx, err)
			}
			ctx = payments.WithCaller(ctx, payments.APIKey{KeyID: key.ID, AccountID: key.AccountID, Environment: env})
			return next(ctx, spec, stream)
		}
	}
}

func refused(ctx context.Context, limits KeyLimits) error {
	ip, err := rpc.PeerIP(ctx)
	if err != nil {
		return apierr.From(ctx, err)
	}
	if !limits.failures.Allow(ratelimit.IPKey(ip)) {
		log.Ctx(ctx).Warn().Msg("refused API keys from an address that keeps sending bad ones")
		return apierr.New(ctx, connect.CodeResourceExhausted, reason.RateLimited)
	}
	log.Ctx(ctx).Info().Msg("refused an unknown or revoked API key")
	return apierr.New(ctx, connect.CodeUnauthenticated, reason.APIKeyInvalid)
}
