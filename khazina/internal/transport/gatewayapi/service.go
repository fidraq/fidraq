package gatewayapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/vanguard"
	"github.com/rs/zerolog/log"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	gatewaypbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/gateway/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/gateway/v1/gatewayv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/ratelimit"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

const (
	answerWithin       = 1500 * time.Millisecond
	trackedIPs         = 100_000
	perIPMinute        = 20_000
	perGatewayIPMinute = 600
	Prefix             = "/v1/gateways/"
)

type Limits struct {
	perIP        *ratelimit.Limiter
	perGatewayIP *ratelimit.Limiter
}

func NewLimits(now func() time.Time) Limits {
	return newLimits(perIPMinute, perGatewayIPMinute, now)
}

func newLimits(perIP, perGatewayIP int, now func() time.Time) Limits {
	return Limits{perIP: ratelimit.New(perIP, trackedIPs, now), perGatewayIP: ratelimit.New(perGatewayIP, trackedIPs, now)}
}

func (l Limits) interceptor() connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			ip, err := rpc.PeerIP(ctx)
			if err != nil {
				return apierr.From(ctx, err)
			}
			if !ratelimit.Allow(ratelimit.Check{Limiter: l.perIP, Key: ratelimit.IPKey(ip)}) {
				log.Ctx(ctx).Info().Str("procedure", spec.Procedure).Msg("refused a gateway notification over its rate limit")
				return apierr.New(ctx, connect.CodeResourceExhausted, reason.RateLimited)
			}
			return next(ctx, spec, stream)
		}
	}
}

func New(traced connect.ServerInterceptor, s payments.GatewayNotificationService, limits Limits) (http.Handler, error) {
	server := connect.NewServer(traced, limits.interceptor(), apierr.Validation())
	gatewayv1connect.RegisterGatewayNotificationServiceHandler(server, &handler{s: s, limits: limits})
	mux := http.NewServeMux()
	if err := vanguard.Mount(mux, server, vanguard.WithMaxReadBytes(payments.MaxNotificationBody)); err != nil {
		return nil, fmt.Errorf("serve gateway notifications over REST: %w", err)
	}
	return mux, nil
}

type handler struct {
	s      payments.GatewayNotificationService
	limits Limits
}

func (h *handler) ReceiveGatewayNotification(ctx context.Context, r *gatewaypbv1.ReceiveGatewayNotificationRequest) (*emptypb.Empty, error) {
	id, err := rpc.Decode(ctx, publicid.Gateway, r.GatewayId)
	if err != nil {
		return nil, err
	}
	ip, err := rpc.PeerIP(ctx)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	if !ratelimit.Allow(ratelimit.Check{Limiter: h.limits.perGatewayIP, Key: id.String() + " " + ratelimit.IPKey(ip)}) {
		log.Ctx(ctx).Info().Str("gateway_id", id.String()).Msg("refused a gateway notification over its rate limit")
		return nil, apierr.New(ctx, connect.CodeResourceExhausted, reason.RateLimited)
	}
	bounded, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	err = h.s.Receive(bounded, payments.ReceiveNotificationRequest{
		GatewayID: id,
		Header:    func(name string) string { return rpc.Header(ctx, name) },
		Body:      r.GetBody().GetData(),
	})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return &emptypb.Empty{}, nil
}
