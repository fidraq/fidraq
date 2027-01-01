package checkout

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	checkoutpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/checkout/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/checkout/v1/checkoutv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

type service struct {
	sessions payments.CheckoutSessionService
	intents  payments.PaymentIntentService
}

func Mount(r chi.Router, traced connect.ServerInterceptor, sessions payments.CheckoutSessionService, intents payments.PaymentIntentService, limits Limits) {
	server := connect.NewServer(traced, customerInterceptor(sessions), apierr.Validation(), limits.interceptor())
	checkoutv1connect.RegisterCheckoutServiceHandler(server, &service{sessions: sessions, intents: intents})
	rpc.Mount(r, server)
}

func (s *service) GetCheckout(ctx context.Context, r *checkoutpbv1.GetCheckoutRequest) (*checkoutpbv1.Checkout, error) {
	id, err := rpc.Decode(ctx, publicid.Session, r.CheckoutSessionId)
	if err != nil {
		return nil, err
	}
	view, err := s.sessions.View(ctx, payments.ViewCheckoutSessionRequest{ID: id})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	checkout, err := toCheckout(view)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return checkout, nil
}

func (s *service) PrepareMethod(ctx context.Context, r *checkoutpbv1.PrepareMethodRequest) (*checkoutpbv1.PrepareMethodResponse, error) {
	id, err := rpc.Decode(ctx, publicid.Session, r.CheckoutSessionId)
	if err != nil {
		return nil, err
	}
	method, err := rpc.Reverse(ctx, methods, r.Method, "method")
	if err != nil {
		return nil, err
	}
	cfg, err := s.sessions.PrepareMethod(ctx, payments.PrepareMethodRequest{SessionID: id, Method: method})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out, err := toCardConfig(cfg)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return out, nil
}

func (s *service) CreateAttempt(ctx context.Context, r *checkoutpbv1.CreateAttemptRequest) (*checkoutpbv1.Attempt, error) {
	intentID, err := rpc.Decode(ctx, publicid.Intent, r.PaymentIntentId)
	if err != nil {
		return nil, err
	}
	in := payments.CreateAttemptRequest{
		IntentID:       intentID,
		IdempotencyKey: r.IdempotencyKey,
		Method:         gateway.MethodCard,
		CardToken:      r.GetCard().GetToken(),
		Browser: gateway.Browser{
			AcceptHeader:   r.Browser.GetAcceptHeader(),
			Language:       r.Browser.GetLanguageCode(),
			ScreenWidth:    int(r.Browser.GetScreenWidth()),
			ScreenHeight:   int(r.Browser.GetScreenHeight()),
			ColorDepth:     int(r.Browser.GetColorDepth()),
			TimeZoneOffset: int(r.Browser.GetTimeZoneOffset()),
		},
		Customer:       fromCustomer(r.CustomerDetails),
		PayerUserAgent: rpc.Header(ctx, "User-Agent"),
	}
	if r.TakeoverAttemptId != nil {
		takeOver, err := rpc.Decode(ctx, publicid.Attempt, *r.TakeoverAttemptId)
		if err != nil {
			return nil, err
		}
		in.TakeOver = &takeOver
	}
	if in.PayerIP, err = rpc.PeerIP(ctx); err != nil {
		return nil, apierr.From(ctx, err)
	}
	a, err := s.intents.CreateAttempt(ctx, in)
	if err != nil {
		return nil, withActiveAttempt(ctx, err)
	}
	attempt, err := toAttempt(a)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return attempt, nil
}

func (s *service) GetAttempt(ctx context.Context, r *checkoutpbv1.GetAttemptRequest) (*checkoutpbv1.Attempt, error) {
	return s.attempt(ctx, r.AttemptId, func(id uuid.UUID) (*payments.CheckoutAttempt, error) {
		return s.intents.GetAttempt(ctx, payments.GetAttemptRequest{ID: id})
	})
}

func (s *service) ContinueAttempt(ctx context.Context, r *checkoutpbv1.ContinueAttemptRequest) (*checkoutpbv1.Attempt, error) {
	return s.attempt(ctx, r.AttemptId, func(id uuid.UUID) (*payments.CheckoutAttempt, error) {
		return s.intents.ContinueAttempt(ctx, payments.ContinueAttemptRequest{ID: id})
	})
}

func (s *service) CancelAttempt(ctx context.Context, r *checkoutpbv1.CancelAttemptRequest) (*checkoutpbv1.Attempt, error) {
	return s.attempt(ctx, r.AttemptId, func(id uuid.UUID) (*payments.CheckoutAttempt, error) {
		return s.intents.CancelAttempt(ctx, payments.CancelAttemptRequest{ID: id})
	})
}

func (s *service) attempt(ctx context.Context, raw string, call func(uuid.UUID) (*payments.CheckoutAttempt, error)) (*checkoutpbv1.Attempt, error) {
	id, err := rpc.Decode(ctx, publicid.Attempt, raw)
	if err != nil {
		return nil, err
	}
	a, err := call(id)
	if err != nil {
		return nil, withActiveAttempt(ctx, err)
	}
	out, err := toAttempt(a)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return out, nil
}

func withActiveAttempt(ctx context.Context, err error) error {
	out := apierr.From(ctx, err)
	var active *payments.ActiveAttemptError
	if !errors.As(err, &active) {
		return out
	}
	a, convErr := active.Checkout()
	if convErr != nil {
		return apierr.From(ctx, convErr)
	}
	attempt, convErr := toAttempt(a)
	if convErr != nil {
		return apierr.From(ctx, convErr)
	}
	detail, convErr := connectproto.NewErrorDetail(&checkoutpbv1.ActiveAttempt{Attempt: attempt})
	if convErr != nil {
		return apierr.From(ctx, convErr)
	}
	return out.WithDetail(detail)
}
