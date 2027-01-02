package payments

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
)

var (
	sharedReader     *sdkmetric.ManualReader
	sharedReaderOnce sync.Once
)

func globalMetrics() *sdkmetric.ManualReader {
	sharedReaderOnce.Do(func() {
		sharedReader = sdkmetric.NewManualReader()
		otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(sharedReader)))
	})
	return sharedReader
}

func collect(t *testing.T, r *sdkmetric.ManualReader) metricdata.ResourceMetrics {
	t.Helper()
	var rm metricdata.ResourceMetrics
	_ = r.Collect(context.Background(), &rm)
	return rm
}

func sumOf(rm metricdata.ResourceMetrics, name string, want ...attribute.KeyValue) int64 {
	var total int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			switch d := m.Data.(type) {
			case metricdata.Sum[int64]:
				for _, p := range d.DataPoints {
					if has(p.Attributes, want) {
						total += p.Value
					}
				}
			case metricdata.Gauge[int64]:
				for _, p := range d.DataPoints {
					if has(p.Attributes, want) {
						total += p.Value
					}
				}
			case metricdata.Histogram[float64]:
				for _, p := range d.DataPoints {
					if has(p.Attributes, want) {
						total += int64(p.Count)
					}
				}
			}
		}
	}
	return total
}

func has(set attribute.Set, want []attribute.KeyValue) bool {
	for _, kv := range want {
		if v, ok := set.Value(kv.Key); !ok || v != kv.Value {
			return false
		}
	}
	return true
}

func TestOutcomesAreCountedOnceTheyCommit(t *testing.T) {
	reader := globalMetrics()
	w := newWorld(t)
	succeededAttrs := []attribute.KeyValue{attribute.String("outcome", "succeeded"), attribute.String("environment", "test")}
	declined := []attribute.KeyValue{attribute.String("code", "card_declined")}
	before := collect(t, reader)

	paidIntent, _ := w.checkout()
	paid := w.pay(paidIntent.ID, gatewaytest.Approve)
	require.Equal(t, succeeded, paid.Status)
	declinedIntent, _ := w.checkout()
	require.Equal(t, failed, w.pay(declinedIntent.ID, gatewaytest.Decline).Status)

	after := collect(t, reader)
	require.Equal(t, int64(1), sumOf(after, "fidraq.payments.attempts", succeededAttrs...)-sumOf(before, "fidraq.payments.attempts", succeededAttrs...))
	require.Equal(t, int64(1), sumOf(after, "fidraq.payments.failures", declined...)-sumOf(before, "fidraq.payments.failures", declined...))
	require.Equal(t, int64(2), sumOf(after, "fidraq.payments.capture.duration")-sumOf(before, "fidraq.payments.capture.duration"))
	require.Equal(t, int64(2), sumOf(after, "fidraq.payments.authentications")-sumOf(before, "fidraq.payments.authentications"))
}

func TestATryThatFailsWithNoAuthenticationResultIsNotCountedAsOne(t *testing.T) {
	from := store.PaymentAttempt{Status: requiresAction, AuthenticationMethod: ptr.To(store.AuthenticationMethodThreeDSecure)}
	to := from
	to.Status = failed
	_, counted := authenticationResult(from, to)
	require.False(t, counted)

	to.AuthenticationStatus = ptr.To(store.AuthenticationStatusUnavailable)
	result, counted := authenticationResult(from, to)
	require.True(t, counted)
	require.Equal(t, "unavailable", result)
}

func TestARolledBackChangeIsNeverCounted(t *testing.T) {
	reader := globalMetrics()
	w := newWorld(t)
	intent, _ := w.checkout()
	a, err := w.insert(intent.ID)
	require.NoError(t, err)
	before := collect(t, reader)
	boom := errors.New("boom")

	err = w.core.inIntent(w.ctx, intent.ID, func(l *locked) error {
		current, err := l.attempt(a.ID)
		if err != nil {
			return err
		}
		if _, err := l.write(w.ctx, processingError(current)); err != nil {
			return err
		}
		return boom
	})

	require.ErrorIs(t, err, boom)
	require.Equal(t, created, w.attempt(a.ID).Status)
	require.Equal(t, sumOf(before, "fidraq.payments.attempts"), sumOf(collect(t, reader), "fidraq.payments.attempts"))
}

func TestTheUnresolvedGaugeCountsCapturesOverAnHour(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	w := newWorld(t)
	watching, err := w.core.watchUnresolved(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, watching.Unregister()) })
	oldIntent, _ := w.checkout()
	old := w.pay(oldIntent.ID, gatewaytest.TimeoutAfterCharging)
	w.exec("UPDATE payment_attempts SET capturing_at = $2 WHERE id = $1", old.ID, w.now().Add(-61*time.Minute))
	freshIntent, _ := w.checkout()
	w.pay(freshIntent.ID, gatewaytest.TimeoutAfterCharging)

	rm := collect(t, reader)

	require.Equal(t, int64(1), sumOf(rm, "fidraq.payments.captures.unresolved", attribute.String("environment", "test")))
	require.Equal(t, int64(0), sumOf(rm, "fidraq.payments.captures.unresolved", attribute.String("environment", "live")))
}

func TestAuthenticationEndsAsPassedFailedOrAbandoned(t *testing.T) {
	challenge := store.AuthenticationMethodThreeDSecure
	passed := store.AuthenticationStatusAuthenticated
	at := func(status store.PaymentAttemptStatus, method *store.AuthenticationMethod) store.PaymentAttempt {
		return store.PaymentAttempt{Status: status, AuthenticationMethod: method, AuthenticationStatus: &passed}
	}
	cases := []struct {
		name     string
		from, to store.PaymentAttempt
		result   string
		counted  bool
	}{
		{"passed and captured", at(requiresAction, &challenge), at(capturing, &challenge), string(passed), true},
		{"the customer left the challenge", at(requiresAction, &challenge), at(expired, &challenge), "abandoned", true},
		{"the merchant canceled during the challenge", at(requiresAction, &challenge), at(canceled, &challenge), "abandoned", true},
		{"never authenticated", at(created, nil), at(expired, nil), "", false},
		{"already past authentication", at(capturing, &challenge), at(succeeded, &challenge), "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			result, counted := authenticationResult(c.from, c.to)
			require.Equal(t, c.counted, counted)
			require.Equal(t, c.result, result)
		})
	}
}

func pointsOf(rm metricdata.ResourceMetrics, name string, want ...attribute.KeyValue) int {
	n := 0
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if d, ok := m.Data.(metricdata.Sum[int64]); ok && m.Name == name {
				for _, p := range d.DataPoints {
					if has(p.Attributes, want) {
						n++
					}
				}
			}
		}
	}
	return n
}

func TestEveryPaymentCounterIsExportedFromZeroSoTheFirstPaymentAfterAStartIsCounted(t *testing.T) {
	reader := globalMetrics()

	CountFromZero(context.Background())

	rm := collect(t, reader)
	for _, env := range store.AllEnvironmentValues() {
		for _, method := range store.AllPaymentMethodTypeValues() {
			base := []attribute.KeyValue{attribute.String("environment", string(env)), attribute.String("payment_method", string(method))}
			for _, outcome := range []store.PaymentAttemptStatus{succeeded, failed, expired, canceled} {
				require.Equal(t, 1, pointsOf(rm, "fidraq.payments.attempts", append(base, attribute.String("outcome", string(outcome)))...), "%s %s %s", env, method, outcome)
			}
			for _, code := range gateway.FailureCodes() {
				require.Equal(t, 1, pointsOf(rm, "fidraq.payments.failures", append(base, attribute.String("code", string(code)))...), "%s %s %s", env, method, code)
			}
			for _, auth := range store.AllAuthenticationMethodValues() {
				require.Equal(t, 1, pointsOf(rm, "fidraq.payments.authentications", append(base, attribute.String("method", string(auth)), attribute.String("result", "abandoned"))...), "%s %s %s", env, method, auth)
				for _, result := range store.AllAuthenticationStatusValues() {
					require.Equal(t, 1, pointsOf(rm, "fidraq.payments.authentications", append(base, attribute.String("method", string(auth)), attribute.String("result", string(result)))...), "%s %s %s %s", env, method, auth, result)
				}
			}
		}
	}
	require.Equal(t, 0, pointsOf(rm, "fidraq.payments.attempts", attribute.String("outcome", string(capturing))), "only outcomes the counter records are started")
}
