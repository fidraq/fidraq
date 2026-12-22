package paymentsapi

import (
	"context"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

type events struct{ s payments.EventService }

func (h *events) GetEvent(ctx context.Context, r *paymentspbv1.GetEventRequest) (*paymentspbv1.Event, error) {
	accountID, env, err := where(ctx, r.AccountId, r.Environment)
	if err != nil {
		return nil, err
	}
	id, err := rpc.Decode(ctx, publicid.Event, r.EventId)
	if err != nil {
		return nil, err
	}
	row, err := h.s.Get(ctx, payments.GetEventRequest{ID: id, AccountID: accountID, Environment: env})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out, err := ReadEvent(row)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	return out, nil
}

func (h *events) ListEvents(ctx context.Context, r *paymentspbv1.ListEventsRequest) (*paymentspbv1.ListEventsResponse, error) {
	accountID, env, err := where(ctx, r.AccountId, r.Environment)
	if err != nil {
		return nil, err
	}
	var after *uuid.UUID
	if r.AfterEventId != "" {
		id, err := rpc.Decode(ctx, publicid.Event, r.AfterEventId)
		if err != nil {
			return nil, err
		}
		after = &id
	}
	page, err := h.s.List(ctx, payments.ListEventsRequest{AccountID: accountID, Environment: env, After: after, Size: r.PageSize})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out := &paymentspbv1.ListEventsResponse{Events: make([]*paymentspbv1.Event, 0, len(page.Events)), HasMore: page.HasMore}
	for _, row := range page.Events {
		e, err := ReadEvent(row)
		if err != nil {
			return nil, apierr.From(ctx, err)
		}
		out.Events = append(out.Events, e)
	}
	return out, nil
}
