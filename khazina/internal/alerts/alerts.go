package alerts

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/rs/zerolog/log"
)

type Kind string

const (
	PaidBeforeCapture   Kind = "paid_before_capture"
	CaptureAfterEnd     Kind = "capture_after_end"
	CaptureUnresolved   Kind = "capture_unresolved"
	GatewayMismatch     Kind = "gateway_mismatch"
	GatewayRejected     Kind = "gateway_rejected"
	GatewayUnexpected   Kind = "gateway_unexpected"
	GatewayCheckFailed  Kind = "gateway_check_failed"
	GatewayCurrencyLost Kind = "gateway_currency_lost"
	DatabaseAway        Kind = "database_away"
	InternalError       Kind = "internal_error"
	UntranslatableError Kind = "untranslatable_error"
)

var kinds = []Kind{
	PaidBeforeCapture,
	CaptureAfterEnd,
	CaptureUnresolved,
	GatewayMismatch,
	GatewayRejected,
	GatewayUnexpected,
	GatewayCheckFailed,
	GatewayCurrencyLost,
	DatabaseAway,
	InternalError,
	UntranslatableError,
}

type Alert struct {
	Kind    Kind
	Message string
	Fields  map[string]string
	Err     error
}

type fieldsKey struct{}

func WithFields(ctx context.Context, fields map[string]string) context.Context {
	merged := map[string]string{}
	if outer, ok := ctx.Value(fieldsKey{}).(map[string]string); ok {
		for k, v := range outer {
			merged[k] = v
		}
	}
	for k, v := range fields {
		merged[k] = v
	}
	return context.WithValue(ctx, fieldsKey{}, merged)
}

var raised = func() metric.Int64Counter {
	c, err := otel.Meter("github.com/fidraq/fidraq/khazina/internal/alerts").Int64Counter("fidraq.alerts",
		metric.WithDescription("Alerts raised, by kind"), metric.WithUnit("{alert}"))
	if err != nil {
		otel.Handle(err)
	}
	return c
}()

func Raise(ctx context.Context, a Alert) {
	raised.Add(ctx, 1, metric.WithAttributes(attribute.String("kind", string(a.Kind))))
	a.Fields = withContextFields(ctx, a.Fields)
	ev := log.Ctx(ctx).Error().Str("alert", string(a.Kind))
	for k, v := range a.Fields {
		ev = ev.Str(k, v)
	}
	if a.Err != nil {
		ev = ev.Err(a.Err)
	}
	ev.Msg(a.Message)
}

func CountFromZero(ctx context.Context) {
	for _, kind := range kinds {
		raised.Add(ctx, 0, metric.WithAttributes(attribute.String("kind", string(kind))))
	}
}

func withContextFields(ctx context.Context, fields map[string]string) map[string]string {
	outer, _ := ctx.Value(fieldsKey{}).(map[string]string)
	if len(outer) == 0 {
		return fields
	}
	merged := make(map[string]string, len(outer)+len(fields))
	for k, v := range outer {
		merged[k] = v
	}
	for k, v := range fields {
		merged[k] = v
	}
	return merged
}
