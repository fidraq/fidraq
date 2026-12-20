package gatewayv1

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	gatewaypbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/gateway/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/gateway/v1/gatewayv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

var (
	environments = map[store.Environment]gatewaypbv1.Environment{
		store.EnvironmentTest: gatewaypbv1.Environment_ENVIRONMENT_TEST,
		store.EnvironmentLive: gatewaypbv1.Environment_ENVIRONMENT_LIVE,
	}
	types = map[store.GatewayType]gatewaypbv1.Gateway_Type{
		store.GatewayTypeMpgs: gatewaypbv1.Gateway_TYPE_MPGS,
	}
)

type service struct {
	gateways payments.GatewayService
}

func New(gateways payments.GatewayService) gatewayv1connect.GatewayServiceHandler {
	return &service{gateways: gateways}
}

func (s *service) CreateGateway(ctx context.Context, r *gatewaypbv1.CreateGatewayRequest) (*gatewaypbv1.Gateway, error) {
	accountID, err := publicid.Decode(publicid.Account, r.AccountId)
	if err != nil {
		return nil, apierr.New(ctx, connect.CodeInvalidArgument, reason.FieldInvalid, reason.Params{"field": "account_id"})
	}
	env, err := rpc.Reverse(ctx, environments, r.Environment, "environment")
	if err != nil {
		return nil, err
	}
	mpgs := r.GetMpgs()
	g, err := s.gateways.Create(ctx, payments.CreateGatewayRequest{
		AccountID:   accountID,
		Environment: env,
		Type:        store.GatewayTypeMpgs,
		Name:        r.DisplayName,
		Credentials: payments.Credentials{Host: mpgs.GetHost(), MerchantID: mpgs.GetMerchantId(), Password: mpgs.GetPassword()},
	})
	if err != nil {
		return nil, failed(ctx, err)
	}
	out, err := toGateway(ctx, g)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return out, nil
}

func (s *service) GetGateway(ctx context.Context, r *gatewaypbv1.GetGatewayRequest) (*gatewaypbv1.Gateway, error) {
	return s.byID(ctx, r.GatewayId, func(id uuid.UUID) (*payments.Gateway, error) {
		return s.gateways.Get(ctx, payments.GetGatewayRequest{ID: id})
	})
}

func (s *service) ListGateways(ctx context.Context, r *gatewaypbv1.ListGatewaysRequest) (*gatewaypbv1.ListGatewaysResponse, error) {
	accountID, err := publicid.Decode(publicid.Account, r.AccountId)
	if err != nil {
		return nil, apierr.New(ctx, connect.CodeInvalidArgument, reason.FieldInvalid, reason.Params{"field": "account_id"})
	}
	env, err := rpc.Reverse(ctx, environments, r.Environment, "environment")
	if err != nil {
		return nil, err
	}
	page, err := rpc.PageOf(ctx, r.PageSize, r.PageToken)
	if err != nil {
		return nil, err
	}
	list, err := s.gateways.List(ctx, payments.ListGatewaysRequest{AccountID: accountID, Environment: env, Page: page})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out := make([]*gatewaypbv1.Gateway, 0, len(list.Items))
	for i := range list.Items {
		g, err := toGateway(ctx, &list.Items[i])
		if err != nil {
			return nil, apierr.From(ctx, err)
		}
		out = append(out, g)
	}
	return &gatewaypbv1.ListGatewaysResponse{Gateways: out, NextPageToken: rpc.TokenOf(list.Next)}, nil
}

func (s *service) UpdateGateway(ctx context.Context, r *gatewaypbv1.UpdateGatewayRequest) (*gatewaypbv1.Gateway, error) {
	gw := r.GetGateway()
	var set []string
	if gw.GetDisplayName() != "" {
		set = append(set, "display_name")
	}
	fields, err := rpc.Mask(ctx, r.GetUpdateMask(), []string{"display_name"}, set)
	if err != nil {
		return nil, err
	}
	in := payments.UpdateGatewayRequest{}
	if fields["display_name"] {
		name := gw.GetDisplayName()
		in.Name = &name
	}
	return s.byID(ctx, r.GatewayId, func(id uuid.UUID) (*payments.Gateway, error) {
		in.ID = id
		return s.gateways.Update(ctx, in)
	})
}

func (s *service) SetGatewayPassword(ctx context.Context, r *gatewaypbv1.SetGatewayPasswordRequest) (*gatewaypbv1.Gateway, error) {
	return s.byID(ctx, r.GatewayId, func(id uuid.UUID) (*payments.Gateway, error) {
		return s.gateways.Update(ctx, payments.UpdateGatewayRequest{ID: id, Password: &r.Password})
	})
}

func (s *service) SetGatewayNotificationSecret(ctx context.Context, r *gatewaypbv1.SetGatewayNotificationSecretRequest) (*gatewaypbv1.Gateway, error) {
	return s.byID(ctx, r.GatewayId, func(id uuid.UUID) (*payments.Gateway, error) {
		return s.gateways.SetNotificationSecret(ctx, payments.SetNotificationSecretRequest{ID: id, Secret: r.NotificationSecret})
	})
}

func (s *service) ClearGatewayNotificationSecret(ctx context.Context, r *gatewaypbv1.ClearGatewayNotificationSecretRequest) (*gatewaypbv1.Gateway, error) {
	return s.byID(ctx, r.GatewayId, func(id uuid.UUID) (*payments.Gateway, error) {
		return s.gateways.ClearNotificationSecret(ctx, payments.ClearNotificationSecretRequest{ID: id})
	})
}

func (s *service) ActivateGateway(ctx context.Context, r *gatewaypbv1.ActivateGatewayRequest) (*gatewaypbv1.Gateway, error) {
	return s.byID(ctx, r.GatewayId, func(id uuid.UUID) (*payments.Gateway, error) {
		return s.gateways.Activate(ctx, payments.ActivateGatewayRequest{ID: id})
	})
}

func (s *service) DeactivateGateway(ctx context.Context, r *gatewaypbv1.DeactivateGatewayRequest) (*gatewaypbv1.Gateway, error) {
	return s.byID(ctx, r.GatewayId, func(id uuid.UUID) (*payments.Gateway, error) {
		return s.gateways.Deactivate(ctx, payments.DeactivateGatewayRequest{ID: id})
	})
}

func (s *service) DeleteGateway(ctx context.Context, r *gatewaypbv1.DeleteGatewayRequest) (*emptypb.Empty, error) {
	id, err := rpc.Decode(ctx, publicid.Gateway, r.GatewayId)
	if err != nil {
		return nil, err
	}
	if err := s.gateways.Delete(ctx, payments.DeleteGatewayRequest{ID: id}); err != nil {
		return nil, apierr.From(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *service) RefreshGatewayCapabilities(ctx context.Context, r *gatewaypbv1.RefreshGatewayCapabilitiesRequest) (*gatewaypbv1.Gateway, error) {
	return s.byID(ctx, r.GatewayId, func(id uuid.UUID) (*payments.Gateway, error) {
		return s.gateways.RefreshCapabilities(ctx, payments.RefreshCapabilitiesRequest{ID: id})
	})
}

func (s *service) byID(ctx context.Context, raw string, call func(uuid.UUID) (*payments.Gateway, error)) (*gatewaypbv1.Gateway, error) {
	id, err := rpc.Decode(ctx, publicid.Gateway, raw)
	if err != nil {
		return nil, err
	}
	g, err := call(id)
	if err != nil {
		return nil, failed(ctx, err)
	}
	out, err := toGateway(ctx, g)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return out, nil
}

func failed(ctx context.Context, err error) error {
	out := apierr.From(ctx, err)
	var verification *payments.VerificationError
	if !errors.As(err, &verification) {
		return out
	}
	g, convErr := toGateway(ctx, verification.Gateway)
	if convErr != nil {
		return apierr.From(ctx, convErr)
	}
	detail, convErr := connectproto.NewErrorDetail(&gatewaypbv1.GatewayCheckFailed{Gateway: g})
	if convErr != nil {
		return apierr.From(ctx, convErr)
	}
	return out.WithDetail(detail)
}

func toGateway(ctx context.Context, g *payments.Gateway) (*gatewaypbv1.Gateway, error) {
	env, err := rpc.Mapped(environments, g.Environment)
	if err != nil {
		return nil, err
	}
	kind, err := rpc.Mapped(types, g.Type)
	if err != nil {
		return nil, err
	}
	state, err := rpc.Mapped(notificationStates, g.Notifications.State)
	if err != nil {
		return nil, err
	}
	return &gatewaypbv1.Gateway{
		Id:                    publicid.Encode(publicid.Gateway, g.ID),
		AccountId:             publicid.Encode(publicid.Account, g.AccountID),
		Environment:           env,
		Type:                  kind,
		DisplayName:           g.Name,
		Host:                  g.Host,
		MerchantId:            g.MerchantID,
		PasswordSet:           g.PasswordSet,
		Capabilities:          &gatewaypbv1.Capabilities{CardBrands: brandNames(g.Capabilities.CardBrands), CurrencyCodes: g.Capabilities.Currencies},
		CapabilitiesCheckTime: rpc.Timestamp(g.CapabilitiesCheckedAt),
		CheckFailTime:         rpc.Timestamp(g.CheckFailedAt),
		CheckFailureReason:    string(g.CheckFailure),
		CheckFailureMessage:   checkFailureMessage(ctx, g),
		RoutedCurrencyCodes:   codesOf(g.RoutedCurrencies),
		CreateTime:            timestamppb.New(g.CreatedAt),
		UpdateTime:            timestamppb.New(g.UpdatedAt),
		Notifications:         &gatewaypbv1.Notifications{State: state, LastReceiveTime: rpc.Timestamp(g.Notifications.ReceivedAt)},
	}, nil
}

var notificationStates = map[payments.NotificationState]gatewaypbv1.Notifications_State{
	payments.NotificationsNotSetUp:      gatewaypbv1.Notifications_STATE_NOT_SET_UP,
	payments.NotificationsNeedPublicURL: gatewaypbv1.Notifications_STATE_NEEDS_PUBLIC_URL,
	payments.NotificationsWaiting:       gatewaypbv1.Notifications_STATE_WAITING,
	payments.NotificationsReceiving:     gatewaypbv1.Notifications_STATE_RECEIVING,
	payments.NotificationsRefused:       gatewaypbv1.Notifications_STATE_REFUSED,
	payments.NotificationsMissing:       gatewaypbv1.Notifications_STATE_MISSING,
}

func checkFailureMessage(ctx context.Context, g *payments.Gateway) string {
	if g.CheckFailure == "" {
		return ""
	}
	return apierr.Localize(ctx, g.CheckFailure, g.CheckFailureParams())
}

func brandNames(brands []gateway.CardBrand) []string {
	out := make([]string, len(brands))
	for i, b := range brands {
		out[i] = string(b)
	}
	return out
}

func codesOf(currencies []money.Currency) []string {
	out := make([]string, 0, len(currencies))
	for _, c := range currencies {
		out = append(out, string(c))
	}
	return out
}
