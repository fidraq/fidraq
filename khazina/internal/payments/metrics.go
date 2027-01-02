package payments

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
)

const (
	meterName     = "github.com/fidraq/fidraq/khazina/internal/payments"
	scrapeTimeout = time.Second
)

var (
	meter = otel.Meter(meterName)

	attemptOutcomes = counter("fidraq.payments.attempts", "Payment attempts that reached an outcome", "{attempt}")
	attemptFailures = counter("fidraq.payments.failures", "Failed payment attempts by failure code", "{attempt}")
	authentications = counter("fidraq.payments.authentications", "Attempts that finished authentication, by method and result", "{attempt}")
	captureDuration = histogram("fidraq.payments.capture.duration", "Time from the move to capturing until the capture settled", "s")
)

func counter(name, description, unit string) metric.Int64Counter {
	c, err := meter.Int64Counter(name, metric.WithDescription(description), metric.WithUnit(unit))
	if err != nil {
		otel.Handle(err)
	}
	return c
}

func histogram(name, description, unit string) metric.Float64Histogram {
	h, err := meter.Float64Histogram(name, metric.WithDescription(description), metric.WithUnit(unit),
		metric.WithExplicitBucketBoundaries(0.25, 0.5, 1, 2, 5, 10, 30, 60, 300, 900, 3600))
	if err != nil {
		otel.Handle(err)
	}
	return h
}

func CountFromZero(ctx context.Context) {
	for _, env := range store.AllEnvironmentValues() {
		for _, method := range store.AllPaymentMethodTypeValues() {
			countFromZero(ctx, attribute.String("environment", string(env)), attribute.String("payment_method", string(method)))
		}
	}
}

func countFromZero(ctx context.Context, base ...attribute.KeyValue) {
	for _, status := range store.AllPaymentAttemptStatusValues() {
		if isEnded(status) || status == succeeded {
			attemptOutcomes.Add(ctx, 0, metric.WithAttributes(append(base, attribute.String("outcome", string(status)))...))
		}
	}
	for _, code := range gateway.FailureCodes() {
		attemptFailures.Add(ctx, 0, metric.WithAttributes(append(base, attribute.String("code", string(code)))...))
	}
	results := []string{"abandoned"}
	for _, r := range store.AllAuthenticationStatusValues() {
		results = append(results, string(r))
	}
	for _, method := range store.AllAuthenticationMethodValues() {
		for _, result := range results {
			authentications.Add(ctx, 0, metric.WithAttributes(append(base, attribute.String("method", string(method)), attribute.String("result", result))...))
		}
	}
}

type statusChange struct{ from, to store.PaymentAttempt }

func recordChanges(ctx context.Context, changes []statusChange, now time.Time) {
	for _, c := range changes {
		if c.from.Status == c.to.Status {
			continue
		}
		base := []attribute.KeyValue{
			attribute.String("environment", string(c.to.Environment)),
			attribute.String("payment_method", string(c.to.PaymentMethodType)),
		}
		if result, ok := authenticationResult(c.from, c.to); ok {
			authentications.Add(ctx, 1, metric.WithAttributes(append(base,
				attribute.String("method", string(ptr.Deref(c.to.AuthenticationMethod))),
				attribute.String("result", result))...))
		}
		if !isEnded(c.to.Status) && c.to.Status != succeeded {
			continue
		}
		attemptOutcomes.Add(ctx, 1, metric.WithAttributes(append(base, attribute.String("outcome", string(c.to.Status)))...))
		if c.to.Status == failed {
			attemptFailures.Add(ctx, 1, metric.WithAttributes(append(base, attribute.String("code", ptr.Deref(c.to.FailureCode)))...))
		}
		if c.from.Status == capturing && c.from.CapturingAt != nil {
			captureDuration.Record(ctx, now.Sub(*c.from.CapturingAt).Seconds(), metric.WithAttributes(append(base, attribute.String("outcome", string(c.to.Status)))...))
		}
	}
}

func authenticationResult(from, to store.PaymentAttempt) (string, bool) {
	if to.AuthenticationMethod == nil || !isOpen(from.Status) {
		return "", false
	}
	switch to.Status {
	case failed:
		return string(ptr.Deref(to.AuthenticationStatus)), to.AuthenticationStatus != nil
	case capturing:
		return string(ptr.Deref(to.AuthenticationStatus)), true
	case expired, canceled:
		return "abandoned", true
	default:
		return "", false
	}
}

func (c *core) watchUnresolved(m metric.Meter) (metric.Registration, error) {
	gauge, err := m.Int64ObservableGauge("fidraq.payments.captures.unresolved",
		metric.WithDescription("Attempts capturing for over an hour right now; a person should check them with the bank"),
		metric.WithUnit("{attempt}"))
	if err != nil {
		return nil, fmt.Errorf("create the unresolved captures gauge: %w", err)
	}
	registration, err := m.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		ctx, cancel := context.WithTimeout(ctx, scrapeTimeout)
		defer cancel()
		now, err := c.now(ctx)
		if err != nil {
			return err
		}
		rows, err := c.queries.CountUnresolvedCaptures(ctx, now.Add(-unresolvedAfter))
		if err != nil {
			return fmt.Errorf("count unresolved captures: %w", err)
		}
		seen := map[store.Environment]int64{store.EnvironmentTest: 0, store.EnvironmentLive: 0}
		for _, r := range rows {
			seen[r.Environment] = r.Captures
		}
		for env, n := range seen {
			o.ObserveInt64(gauge, n, metric.WithAttributes(attribute.String("environment", string(env))))
		}
		return nil
	}, gauge)
	if err != nil {
		return nil, fmt.Errorf("watch unresolved captures: %w", err)
	}
	return registration, nil
}
