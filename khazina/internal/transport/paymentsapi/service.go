package paymentsapi

import (
	"context"
	"net/http"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/cors"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1/paymentsv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

type Services struct {
	Intents  payments.PaymentIntentService
	Sessions payments.CheckoutSessionService
	Links    payments.PaymentLinkService
	Domains  payments.PaymentMethodDomainService
	Settings payments.PaymentSettingsService
	Events   payments.EventService
}

const RESTPrefix = "/v1"

type API struct {
	server *connect.Server
	rest   http.Handler
}

func New(traced connect.ServerInterceptor, s Services, callers connect.ServerInterceptor) (*API, error) {
	server := rpc.NewServer(traced, callers, apierr.Validation())
	Register(server, s)
	rest, err := rpc.REST(server, rpc.MaxRequestBytes)
	if err != nil {
		return nil, err
	}
	return &API{server: server, rest: rest}, nil
}

func (a *API) Mount(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(cors.New(cors.Options{
			AllowedOrigins: []string{"*"},
			AllowedMethods: []string{http.MethodHead, http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete},
			AllowedHeaders: []string{"*"},
			ExposedHeaders: []string{"Request-Id"},
		}).Handler)
		rpc.MountStrict(r, a.server)
		r.Mount(RESTPrefix, a.rest)
	})
}

func Register(server *connect.Server, s Services) []string {
	paymentsv1connect.RegisterPaymentIntentServiceHandler(server, &intents{s.Intents})
	paymentsv1connect.RegisterCheckoutSessionServiceHandler(server, &sessions{s.Sessions})
	paymentsv1connect.RegisterPaymentLinkServiceHandler(server, &links{s.Links})
	paymentsv1connect.RegisterPaymentMethodDomainServiceHandler(server, &domains{s.Domains})
	paymentsv1connect.RegisterPaymentSettingsServiceHandler(server, &settings{s.Settings})
	paymentsv1connect.RegisterEventServiceHandler(server, &events{s.Events})
	return []string{
		paymentsv1connect.PaymentIntentServiceName,
		paymentsv1connect.CheckoutSessionServiceName,
		paymentsv1connect.PaymentLinkServiceName,
		paymentsv1connect.PaymentMethodDomainServiceName,
		paymentsv1connect.PaymentSettingsServiceName,
		paymentsv1connect.EventServiceName,
	}
}

type intents struct{ s payments.PaymentIntentService }

func (h *intents) GetPaymentIntent(ctx context.Context, r *paymentspbv1.GetPaymentIntentRequest) (*paymentspbv1.PaymentIntent, error) {
	id, err := rpc.Decode(ctx, publicid.Intent, r.PaymentIntentId)
	if err != nil {
		return nil, err
	}
	p, err := h.s.Get(ctx, payments.GetPaymentIntentRequest{ID: id})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out, err := toIntent(*p)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return out, nil
}

func (h *intents) ListPaymentIntents(ctx context.Context, r *paymentspbv1.ListPaymentIntentsRequest) (*paymentspbv1.ListPaymentIntentsResponse, error) {
	accountID, env, err := where(ctx, r.AccountId, r.Environment)
	if err != nil {
		return nil, err
	}
	page, err := rpc.PageOf(ctx, r.PageSize, r.PageToken)
	if err != nil {
		return nil, err
	}
	in := payments.ListPaymentIntentsRequest{AccountID: accountID, Environment: env, ExternalID: r.ExternalId, PayerEmail: r.PayerEmail, Amount: r.Amount, Currency: r.CurrencyCode, NeedsAttention: r.NeedsAttention, Page: page}
	for _, state := range r.States {
		status, err := rpc.Reverse(ctx, intentStates, state, "states")
		if err != nil {
			return nil, err
		}
		in.Statuses = append(in.Statuses, status)
	}
	list, err := h.s.List(ctx, in)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	items, err := listOf(list.Items, toIntent)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return &paymentspbv1.ListPaymentIntentsResponse{PaymentIntents: items, NextPageToken: rpc.TokenOf(list.Next)}, nil
}

func (h *intents) CancelPaymentIntent(ctx context.Context, r *paymentspbv1.CancelPaymentIntentRequest) (*paymentspbv1.PaymentIntent, error) {
	id, err := rpc.Decode(ctx, publicid.Intent, r.PaymentIntentId)
	if err != nil {
		return nil, err
	}
	p, err := h.s.Cancel(ctx, payments.CancelPaymentIntentRequest{ID: id})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out, err := toIntent(*p)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return out, nil
}

func (h *intents) ListAttempts(ctx context.Context, r *paymentspbv1.ListAttemptsRequest) (*paymentspbv1.ListAttemptsResponse, error) {
	id, err := rpc.Decode(ctx, publicid.Intent, r.PaymentIntentId)
	if err != nil {
		return nil, err
	}
	page, err := rpc.PageOf(ctx, r.PageSize, r.PageToken)
	if err != nil {
		return nil, err
	}
	list, err := h.s.ListAttempts(ctx, payments.ListAttemptsRequest{IntentID: id, Page: page})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	items, err := listOf(list.Items, toAttempt)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return &paymentspbv1.ListAttemptsResponse{Attempts: items, NextPageToken: rpc.TokenOf(list.Next)}, nil
}

func (h *intents) ListGatewayRequests(ctx context.Context, r *paymentspbv1.ListGatewayRequestsRequest) (*paymentspbv1.ListGatewayRequestsResponse, error) {
	id, err := rpc.Decode(ctx, publicid.Intent, r.PaymentIntentId)
	if err != nil {
		return nil, err
	}
	page, err := rpc.PageOf(ctx, r.PageSize, r.PageToken)
	if err != nil {
		return nil, err
	}
	list, err := h.s.ListGatewayRequests(ctx, payments.ListGatewayRequestsRequest{IntentID: id, Page: page})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	items := make([]*paymentspbv1.GatewayRequest, 0, len(list.Items))
	for _, item := range list.Items {
		items = append(items, toGatewayRequest(item))
	}
	return &paymentspbv1.ListGatewayRequestsResponse{GatewayRequests: items, NextPageToken: rpc.TokenOf(list.Next)}, nil
}

type sessions struct {
	s payments.CheckoutSessionService
}

func (h *sessions) CreateCheckoutSession(ctx context.Context, r *paymentspbv1.CreateCheckoutSessionRequest) (*paymentspbv1.CheckoutSession, error) {
	accountID, env, err := where(ctx, r.AccountId, r.Environment)
	if err != nil {
		return nil, err
	}
	var lifetime time.Duration
	if r.Ttl != nil {
		if err := r.Ttl.CheckValid(); err != nil {
			return nil, apierr.New(ctx, connect.CodeInvalidArgument, reason.DurationInvalid, reason.Params{"field": "ttl"})
		}
		lifetime = r.Ttl.AsDuration()
		if lifetime <= 0 {
			return nil, apierr.New(ctx, connect.CodeInvalidArgument, reason.DurationNotPositive, reason.Params{"field": "ttl"})
		}
	}
	mode := store.CheckoutUiModeHostedPage
	if r.UiMode != paymentspbv1.UiMode_UI_MODE_UNSPECIFIED {
		mode, err = rpc.Reverse(ctx, uiModes, r.UiMode, "ui_mode")
		if err != nil {
			return nil, err
		}
	}
	key, err := keyOf(ctx, r.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	cs, err := h.s.Create(ctx, payments.CreateCheckoutSessionRequest{
		UIMode:      mode,
		ReturnURL:   r.ReturnUrl,
		AccountID:   accountID,
		Environment: env,
		Money:       payments.Money{Amount: r.Amount, Currency: r.CurrencyCode},
		Description: r.Description,
		ExternalID:  r.ExternalId,
		Customer:    customerOf(r.Customer),
		ExpiresIn:   lifetime,
		Metadata:    r.Metadata,
		Key:         key,
		Fields:      fieldsOf(r.CustomerFields),
	})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out, err := toSession(*cs)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return out, nil
}

func (h *sessions) GetCheckoutSession(ctx context.Context, r *paymentspbv1.GetCheckoutSessionRequest) (*paymentspbv1.CheckoutSession, error) {
	id, err := rpc.Decode(ctx, publicid.Session, r.CheckoutSessionId)
	if err != nil {
		return nil, err
	}
	cs, err := h.s.Get(ctx, payments.GetCheckoutSessionRequest{ID: id})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out, err := toSession(*cs)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return out, nil
}

func (h *sessions) CancelCheckoutSession(ctx context.Context, r *paymentspbv1.CancelCheckoutSessionRequest) (*paymentspbv1.CheckoutSession, error) {
	id, err := rpc.Decode(ctx, publicid.Session, r.CheckoutSessionId)
	if err != nil {
		return nil, err
	}
	cs, err := h.s.Cancel(ctx, payments.CancelCheckoutSessionRequest{ID: id})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out, err := toSession(*cs)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return out, nil
}

func (h *sessions) ListCheckoutSessions(ctx context.Context, r *paymentspbv1.ListCheckoutSessionsRequest) (*paymentspbv1.ListCheckoutSessionsResponse, error) {
	accountID, env, err := where(ctx, r.AccountId, r.Environment)
	if err != nil {
		return nil, err
	}
	page, err := rpc.PageOf(ctx, r.PageSize, r.PageToken)
	if err != nil {
		return nil, err
	}
	in := payments.ListCheckoutSessionsRequest{AccountID: accountID, Environment: env, Page: page}
	if r.PaymentLinkId != nil {
		linkID, err := rpc.Decode(ctx, publicid.Link, *r.PaymentLinkId)
		if err != nil {
			return nil, err
		}
		in.LinkID = &linkID
	}
	if r.PaymentIntentId != nil {
		intentID, err := rpc.Decode(ctx, publicid.Intent, *r.PaymentIntentId)
		if err != nil {
			return nil, err
		}
		in.IntentID = &intentID
	}
	list, err := h.s.List(ctx, in)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	items, err := listOf(list.Items, toSession)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return &paymentspbv1.ListCheckoutSessionsResponse{CheckoutSessions: items, NextPageToken: rpc.TokenOf(list.Next)}, nil
}

type links struct{ s payments.PaymentLinkService }

func (h *links) CreatePaymentLink(ctx context.Context, r *paymentspbv1.CreatePaymentLinkRequest) (*paymentspbv1.PaymentLink, error) {
	accountID, env, err := where(ctx, r.AccountId, r.Environment)
	if err != nil {
		return nil, err
	}
	key, err := keyOf(ctx, r.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	in := payments.CreatePaymentLinkRequest{
		AccountID:   accountID,
		Environment: env,
		Money:       payments.Money{Amount: r.Amount, Currency: r.CurrencyCode},
		Description: r.Description,
		Metadata:    r.Metadata,
		Key:         key,
		Fields:      fieldsOf(r.CustomerFields),
	}
	if r.ExpireTime != nil {
		at, err := timeOf(ctx, r.ExpireTime.CheckValid(), r.ExpireTime.AsTime())
		if err != nil {
			return nil, err
		}
		in.ExpiresAt = &at
	}
	link, err := h.s.Create(ctx, in)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out, err := toLink(*link)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return out, nil
}

func (h *links) GetPaymentLink(ctx context.Context, r *paymentspbv1.GetPaymentLinkRequest) (*paymentspbv1.PaymentLink, error) {
	id, err := rpc.Decode(ctx, publicid.Link, r.PaymentLinkId)
	if err != nil {
		return nil, err
	}
	link, err := h.s.Get(ctx, payments.GetPaymentLinkRequest{ID: id})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out, err := toLink(*link)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return out, nil
}

func (h *links) ListPaymentLinks(ctx context.Context, r *paymentspbv1.ListPaymentLinksRequest) (*paymentspbv1.ListPaymentLinksResponse, error) {
	accountID, env, err := where(ctx, r.AccountId, r.Environment)
	if err != nil {
		return nil, err
	}
	page, err := rpc.PageOf(ctx, r.PageSize, r.PageToken)
	if err != nil {
		return nil, err
	}
	list, err := h.s.List(ctx, payments.ListPaymentLinksRequest{AccountID: accountID, Environment: env, Page: page})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	items, err := listOf(list.Items, toLink)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return &paymentspbv1.ListPaymentLinksResponse{PaymentLinks: items, NextPageToken: rpc.TokenOf(list.Next)}, nil
}

func (h *links) UpdatePaymentLink(ctx context.Context, r *paymentspbv1.UpdatePaymentLinkRequest) (*paymentspbv1.PaymentLink, error) {
	id, err := rpc.Decode(ctx, publicid.Link, r.PaymentLinkId)
	if err != nil {
		return nil, err
	}
	in, err := linkUpdate(ctx, id, r)
	if err != nil {
		return nil, err
	}
	link, err := h.s.Update(ctx, in)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out, err := toLink(*link)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return out, nil
}

func linkUpdate(ctx context.Context, id uuid.UUID, r *paymentspbv1.UpdatePaymentLinkRequest) (payments.UpdatePaymentLinkRequest, error) {
	link := r.GetPaymentLink()
	var set []string
	if link.GetActive() {
		set = append(set, "active")
	}
	if link.GetExpireTime() != nil {
		set = append(set, "expire_time")
	}
	fields, err := rpc.Mask(ctx, r.GetUpdateMask(), []string{"active", "expire_time"}, set)
	if err != nil {
		return payments.UpdatePaymentLinkRequest{}, err
	}
	in := payments.UpdatePaymentLinkRequest{ID: id}
	if fields["active"] {
		active := link.GetActive()
		in.IsActive = &active
	}
	if !fields["expire_time"] {
		return in, nil
	}
	t := link.GetExpireTime()
	if t == nil {
		in.ClearExpiry = true
		return in, nil
	}
	at, err := timeOf(ctx, t.CheckValid(), t.AsTime())
	if err != nil {
		return payments.UpdatePaymentLinkRequest{}, err
	}
	in.ExpiresAt = &at
	return in, nil
}

func timeOf(ctx context.Context, invalid error, at time.Time) (time.Time, error) {
	if invalid != nil {
		return time.Time{}, apierr.New(ctx, connect.CodeInvalidArgument, reason.TimeInvalid, reason.Params{"field": "expire_time"})
	}
	return at, nil
}
