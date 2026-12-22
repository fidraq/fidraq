package developerv1

import (
	"context"

	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	paystore "github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	developerpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1/developerv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

var payEnvironments = map[paystore.Environment]developerpbv1.Environment{
	paystore.EnvironmentTest: developerpbv1.Environment_ENVIRONMENT_TEST,
	paystore.EnvironmentLive: developerpbv1.Environment_ENVIRONMENT_LIVE,
}

var deliveryStates = map[paystore.WebhookDeliveryStatus]developerpbv1.WebhookDelivery_State{
	paystore.WebhookDeliveryStatusPending:   developerpbv1.WebhookDelivery_STATE_PENDING,
	paystore.WebhookDeliveryStatusSucceeded: developerpbv1.WebhookDelivery_STATE_SUCCEEDED,
	paystore.WebhookDeliveryStatusFailed:    developerpbv1.WebhookDelivery_STATE_FAILED,
}

var deliveryFailures = map[string]developerpbv1.WebhookDelivery_Failure{
	"":           developerpbv1.WebhookDelivery_FAILURE_UNSPECIFIED,
	"timeout":    developerpbv1.WebhookDelivery_FAILURE_TIMEOUT,
	"dns":        developerpbv1.WebhookDelivery_FAILURE_DNS,
	"tls":        developerpbv1.WebhookDelivery_FAILURE_TLS,
	"refused":    developerpbv1.WebhookDelivery_FAILURE_REFUSED,
	"not_public": developerpbv1.WebhookDelivery_FAILURE_NOT_PUBLIC,
	"not_https":  developerpbv1.WebhookDelivery_FAILURE_NOT_HTTPS,
	"connection": developerpbv1.WebhookDelivery_FAILURE_CONNECTION,
}

var endpointFields = []string{"url", "description", "event_types", "enabled"}

type webhooks struct {
	s payments.WebhookEndpointService
}

func NewWebhooks(s payments.WebhookEndpointService) developerv1connect.WebhookEndpointServiceHandler {
	return &webhooks{s: s}
}

func (h *webhooks) CreateWebhookEndpoint(ctx context.Context, r *developerpbv1.CreateWebhookEndpointRequest) (*developerpbv1.WebhookEndpoint, error) {
	accountID, err := rpc.Decode(ctx, publicid.Account, r.AccountId)
	if err != nil {
		return nil, err
	}
	env, err := rpc.Reverse(ctx, payEnvironments, r.Environment, "environment")
	if err != nil {
		return nil, err
	}
	e := r.GetWebhookEndpoint()
	created, err := h.s.Create(ctx, payments.CreateWebhookEndpointRequest{AccountID: accountID, Environment: env, Fields: payments.WebhookEndpointFields{
		URL: e.GetUrl(), Description: e.GetDescription(), EventTypes: e.GetEventTypes(), Enabled: true,
	}})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return toEndpoint(ctx, *created)
}

func (h *webhooks) ListWebhookEndpoints(ctx context.Context, r *developerpbv1.ListWebhookEndpointsRequest) (*developerpbv1.ListWebhookEndpointsResponse, error) {
	accountID, err := rpc.Decode(ctx, publicid.Account, r.AccountId)
	if err != nil {
		return nil, err
	}
	env, err := rpc.Reverse(ctx, payEnvironments, r.Environment, "environment")
	if err != nil {
		return nil, err
	}
	list, err := h.s.List(ctx, accountID, env)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out := &developerpbv1.ListWebhookEndpointsResponse{WebhookEndpoints: make([]*developerpbv1.WebhookEndpoint, 0, len(list)), MaxWebhookEndpoints: payments.MaxWebhookEndpoints}
	for _, e := range list {
		pb, err := toEndpoint(ctx, e)
		if err != nil {
			return nil, err
		}
		out.WebhookEndpoints = append(out.WebhookEndpoints, pb)
	}
	return out, nil
}

func (h *webhooks) GetWebhookEndpoint(ctx context.Context, r *developerpbv1.GetWebhookEndpointRequest) (*developerpbv1.WebhookEndpoint, error) {
	id, err := rpc.Decode(ctx, publicid.Endpoint, r.WebhookEndpointId)
	if err != nil {
		return nil, err
	}
	e, err := h.s.Get(ctx, id)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return toEndpoint(ctx, *e)
}

func (h *webhooks) UpdateWebhookEndpoint(ctx context.Context, r *developerpbv1.UpdateWebhookEndpointRequest) (*developerpbv1.WebhookEndpoint, error) {
	id, err := rpc.Decode(ctx, publicid.Endpoint, r.WebhookEndpointId)
	if err != nil {
		return nil, err
	}
	e := r.GetWebhookEndpoint()
	var set []string
	if e.GetUrl() != "" {
		set = append(set, "url")
	}
	if e.GetDescription() != "" {
		set = append(set, "description")
	}
	if len(e.GetEventTypes()) > 0 {
		set = append(set, "event_types")
	}
	if e.GetEnabled() {
		set = append(set, "enabled")
	}
	fields, err := rpc.Mask(ctx, r.GetUpdateMask(), endpointFields, set)
	if err != nil {
		return nil, err
	}
	mask := make([]string, 0, len(fields))
	for _, f := range endpointFields {
		if fields[f] {
			mask = append(mask, f)
		}
	}
	updated, err := h.s.Update(ctx, payments.UpdateWebhookEndpointRequest{ID: id, Mask: mask, Fields: payments.WebhookEndpointFields{
		URL: e.GetUrl(), Description: e.GetDescription(), EventTypes: e.GetEventTypes(), Enabled: e.GetEnabled(),
	}})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return toEndpoint(ctx, *updated)
}

func (h *webhooks) DeleteWebhookEndpoint(ctx context.Context, r *developerpbv1.DeleteWebhookEndpointRequest) (*emptypb.Empty, error) {
	id, err := rpc.Decode(ctx, publicid.Endpoint, r.WebhookEndpointId)
	if err != nil {
		return nil, err
	}
	if err := h.s.Delete(ctx, id); err != nil {
		return nil, apierr.From(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (h *webhooks) RevealWebhookSecret(ctx context.Context, r *developerpbv1.RevealWebhookSecretRequest) (*developerpbv1.RevealWebhookSecretResponse, error) {
	id, err := rpc.Decode(ctx, publicid.Endpoint, r.WebhookEndpointId)
	if err != nil {
		return nil, err
	}
	secret, err := h.s.RevealSecret(ctx, id)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return &developerpbv1.RevealWebhookSecretResponse{Secret: secret}, nil
}

func (h *webhooks) ListWebhookDeliveries(ctx context.Context, r *developerpbv1.ListWebhookDeliveriesRequest) (*developerpbv1.ListWebhookDeliveriesResponse, error) {
	id, err := rpc.Decode(ctx, publicid.Endpoint, r.WebhookEndpointId)
	if err != nil {
		return nil, err
	}
	page, err := rpc.PageOf(ctx, r.PageSize, r.PageToken)
	if err != nil {
		return nil, err
	}
	list, err := h.s.Deliveries(ctx, payments.ListWebhookDeliveriesRequest{EndpointID: id, Page: page})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out := &developerpbv1.ListWebhookDeliveriesResponse{NextPageToken: rpc.TokenOf(list.Next)}
	for _, d := range list.Items {
		pb, err := toDelivery(ctx, d)
		if err != nil {
			return nil, err
		}
		out.WebhookDeliveries = append(out.WebhookDeliveries, pb)
	}
	return out, nil
}

func (h *webhooks) ResendWebhookEvent(ctx context.Context, r *developerpbv1.ResendWebhookEventRequest) (*developerpbv1.WebhookDelivery, error) {
	id, err := rpc.Decode(ctx, publicid.Endpoint, r.WebhookEndpointId)
	if err != nil {
		return nil, err
	}
	eventID, err := rpc.Decode(ctx, publicid.Event, r.EventId)
	if err != nil {
		return nil, err
	}
	d, err := h.s.Resend(ctx, id, eventID)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return toDelivery(ctx, *d)
}

func toEndpoint(ctx context.Context, e payments.WebhookEndpoint) (*developerpbv1.WebhookEndpoint, error) {
	env, err := rpc.Mapped(payEnvironments, e.Environment)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return &developerpbv1.WebhookEndpoint{
		Id:               publicid.Encode(publicid.Endpoint, e.ID),
		Environment:      env,
		Url:              e.URL,
		Description:      e.Description,
		EventTypes:       e.EventTypes,
		Enabled:          e.Enabled,
		DisableTime:      rpc.Timestamp(e.DisabledAt),
		FirstFailureTime: rpc.Timestamp(e.FailingSince),
		TurnOffTime:      rpc.Timestamp(e.TurnOffAt),
		Secret:           e.Secret,
		CreateTime:       timestamppb.New(e.CreatedAt),
		UpdateTime:       timestamppb.New(e.UpdatedAt),
	}, nil
}

func toDelivery(ctx context.Context, d payments.WebhookDelivery) (*developerpbv1.WebhookDelivery, error) {
	state, err := rpc.Mapped(deliveryStates, d.Status)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	failure, err := rpc.Mapped(deliveryFailures, d.Error)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out := &developerpbv1.WebhookDelivery{
		EventId:         publicid.Encode(publicid.Event, d.EventID),
		EventType:       d.EventType,
		State:           state,
		AttemptCount:    int32(d.Attempts),
		ResponseBody:    d.ResponseBody,
		Failure:         failure,
		LastAttemptTime: rpc.Timestamp(d.LastAttemptAt),
		NextAttemptTime: rpc.Timestamp(d.NextAttemptAt),
		CreateTime:      timestamppb.New(d.CreatedAt),
	}
	if d.ResponseStatus != nil {
		out.ResponseStatus = int32(*d.ResponseStatus)
	}
	return out, nil
}
