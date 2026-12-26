package rpc

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/rs/zerolog/log"
)

func Observed(tracing connect.ServerInterceptor) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return tracing(func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			logger := log.Ctx(ctx).With().Str("procedure", spec.Procedure).Logger()
			return next(logger.WithContext(ctx), spec, stream)
		})
	}
}
