package payments

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
)

type dbRequestLog struct {
	queries store.Querier
}

func NewRequestLog(queries store.Querier) gateway.RequestLog {
	return &dbRequestLog{queries: queries}
}

func (l *dbRequestLog) Start(ctx context.Context, r gateway.LoggedRequest) (uuid.UUID, error) {
	return l.queries.StartGatewayRequest(ctx, store.StartGatewayRequestParams{
		AccountID:        r.Tags.AccountID,
		Environment:      store.Environment(r.Tags.Environment),
		GatewayID:        r.Tags.GatewayID,
		PaymentIntentID:  r.Tags.IntentID,
		PaymentAttemptID: r.Tags.AttemptID,
		Method:           r.Method,
		URL:              text(r.URL),
		RequestHeaders:   text(r.Headers),
		RequestBody:      optionalText(r.Body),
	})
}

func (l *dbRequestLog) Finish(ctx context.Context, id uuid.UUID, r gateway.LoggedResponse) error {
	var status *int16
	if r.HTTPStatus != nil {
		s := int16(*r.HTTPStatus)
		status = &s
	}
	return l.queries.FinishGatewayRequest(ctx, store.FinishGatewayRequestParams{
		ID:              id,
		HTTPStatus:      status,
		ResponseHeaders: optionalText(r.Headers),
		ResponseBody:    optionalText(r.Body),
		Error:           optionalText(r.Error),
	})
}

func text(s string) string {
	replacement := string(utf8.RuneError)
	return strings.ReplaceAll(strings.ToValidUTF8(s, replacement), "\x00", replacement)
}

func optionalText(s *string) *string {
	if s == nil {
		return nil
	}
	clean := text(*s)
	return &clean
}
