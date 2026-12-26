package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/fidraq/fidraq/khazina/internal/transport/middleware"
)

func TestTracesKeepTheRouteAndNeverThePath(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	r := chi.NewRouter()
	r.Use(middleware.ZeroLogger)
	r.Get("/c/{session}", func(http.ResponseWriter, *http.Request) {})
	h := traced(r, otelhttp.WithTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))))

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/c/cs_live_secret123", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/nowhere/cs_live_secret456", nil))

	ended := spans.Ended()
	require.Len(t, ended, 2)
	attrs := map[string]string{}
	for _, a := range ended[0].Attributes() {
		attrs[string(a.Key)] = a.Value.String()
	}
	require.Equal(t, "/c/{session}", attrs["http.route"])
	require.Equal(t, "GET /c/{session}", ended[0].Name())
	for _, span := range ended {
		require.NotContains(t, span.Name(), "cs_live_secret")
		for _, a := range span.Attributes() {
			require.NotContains(t, a.Value.String(), "cs_live_secret", "the span attribute %s carries the session id", a.Key)
		}
	}
}
