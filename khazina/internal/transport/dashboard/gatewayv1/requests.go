package gatewayv1

import (
	"context"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	gatewaypbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/gateway/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/gateway/v1/gatewayv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

type requests struct {
	intents payments.PaymentIntentService
}

func NewRequests(intents payments.PaymentIntentService) gatewayv1connect.GatewayRequestServiceHandler {
	return &requests{intents: intents}
}

func (s *requests) ListGatewayRequests(ctx context.Context, r *gatewaypbv1.ListGatewayRequestsRequest) (*gatewaypbv1.ListGatewayRequestsResponse, error) {
	id, err := rpc.Decode(ctx, publicid.Intent, r.PaymentIntentId)
	if err != nil {
		return nil, err
	}
	page, err := rpc.PageOf(ctx, r.PageSize, r.PageToken)
	if err != nil {
		return nil, err
	}
	list, err := s.intents.ListGatewayRequests(ctx, payments.ListGatewayRequestsRequest{IntentID: id, Page: page})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	items := make([]*gatewaypbv1.GatewayRequest, 0, len(list.Items))
	for _, item := range list.Items {
		items = append(items, toGatewayRequest(item))
	}
	return &gatewaypbv1.ListGatewayRequestsResponse{GatewayRequests: items, NextPageToken: rpc.TokenOf(list.Next)}, nil
}

func toGatewayRequest(r payments.GatewayRequest) *gatewaypbv1.GatewayRequest {
	out := &gatewaypbv1.GatewayRequest{
		Id:              publicid.Encode(publicid.GatewayRequest, r.ID),
		HttpMethod:      r.Method,
		Url:             r.URL,
		RequestHeaders:  r.RequestHeaders,
		RequestBody:     r.RequestBody,
		ResponseHeaders: r.ResponseHeaders,
		ResponseBody:    r.ResponseBody,
		HttpStatus:      int32(r.HTTPStatus),
		Error:           r.Error,
		StartTime:       timestamppb.New(r.StartedAt),
		FinishTime:      rpc.Timestamp(r.FinishedAt),
	}
	if r.AttemptID != nil {
		out.AttemptId = publicid.Encode(publicid.Attempt, *r.AttemptID)
	}
	return out
}
