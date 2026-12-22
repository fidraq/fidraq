package alerts

import (
	"context"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/rs/zerolog/log"
)

const sendTimeout = 5 * time.Second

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
	InternalError       Kind = "internal_error"
	UntranslatableError Kind = "untranslatable_error"
)

type Alert struct {
	Kind    Kind
	Message string
	Fields  map[string]string
	Err     error
}

type Sender interface {
	Send(ctx context.Context, a Alert, at time.Time) error
}

type (
	senderKey struct{}
	fieldsKey struct{}
)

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

func WithSender(ctx context.Context, s Sender) context.Context {
	return context.WithValue(ctx, senderKey{}, s)
}

var raised = func() metric.Int64Counter {
	c, err := otel.Meter("github.com/fidraq/fidraq/khazina/internal/alerts").Int64Counter("fidraq.alerts",
		metric.WithDescription("Alerts raised, by kind, before deduplication"), metric.WithUnit("{alert}"))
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

	s, ok := ctx.Value(senderKey{}).(Sender)
	if !ok {
		return
	}
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
	defer cancel()
	if err := s.Send(sendCtx, a, time.Now()); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("undelivered_alert", string(a.Kind)).Msg("the alert could not be queued for delivery; it is only in this log")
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
