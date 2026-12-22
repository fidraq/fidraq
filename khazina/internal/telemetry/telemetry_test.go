package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

func TestWithNothingSetMetricsAreScrapedAndNothingIsPushed(t *testing.T) {
	for _, k := range []string{"OTEL_TRACES_EXPORTER", "OTEL_METRICS_EXPORTER", "OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT"} {
		t.Setenv(k, "")
	}
	tel, err := Setup(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, tel.Shutdown(context.Background())) })
	require.False(t, tel.Tracing)
	require.False(t, tel.Pushing)

	c, err := otel.Meter("test").Int64Counter("fidraq.test.things", metric.WithUnit("{thing}"))
	require.NoError(t, err)
	c.Add(context.Background(), 3)

	rec := httptest.NewRecorder()
	tel.Metrics.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Contains(t, rec.Body.String(), "fidraq_test_things_total 3")
	require.Contains(t, rec.Body.String(), "go_goroutine", "runtime metrics are on")
}

func TestTracesAreExportedOnlyWhenAskedFor(t *testing.T) {
	t.Setenv("OTEL_TRACES_EXPORTER", "console")
	t.Setenv("OTEL_METRICS_EXPORTER", "none")
	tel, err := Setup(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, tel.Shutdown(context.Background())) })
	require.True(t, tel.Tracing)
	require.False(t, tel.Pushing)

	t.Setenv("OTEL_TRACES_EXPORTER", "none")
	off, err := Setup(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, off.Shutdown(context.Background())) })
	require.False(t, off.Tracing)
}
