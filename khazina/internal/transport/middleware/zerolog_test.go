package middleware

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestEveryRequestLogLineCarriesTheTraceAndTheSpanIsNamedAfterTheRoute(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&logs)
	t.Cleanup(func() { log.Logger = previous })
	spans := tracetest.NewSpanRecorder()
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)).Tracer("test")

	r := chi.NewRouter()
	r.Use(ZeroLogger)
	r.Get("/things/{id}", func(w http.ResponseWriter, r *http.Request) {
		log.Ctx(r.Context()).Info().Msg("inside")
	})
	ctx, span := tracer.Start(t.Context(), "http")
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/things/42", nil).WithContext(ctx))
	span.End()

	traceID := span.SpanContext().TraceID().String()
	require.Equal(t, 2, bytes.Count(logs.Bytes(), []byte(`"trace_id":"`+traceID+`"`)), "the handler's line and the access line")
	require.Equal(t, "GET /things/{id}", spans.Ended()[0].Name())
}

func TestACallerCannotChooseTheTraceIDInOurLogs(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&logs)
	t.Cleanup(func() { log.Logger = previous })

	r := chi.NewRouter()
	r.Use(ZeroLogger)
	r.Get("/health", func(http.ResponseWriter, *http.Request) {})
	h := otelhttp.NewHandler(r, "http", otelhttp.WithPublicEndpointFn(func(*http.Request) bool { return true }))
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	h.ServeHTTP(httptest.NewRecorder(), req)

	require.NotEmpty(t, logs.String())
	require.NotContains(t, logs.String(), "4bf92f3577b34da6a3ce929d0e0e4736", "with tracing off, nothing reads the header")
}

func TestTheAccessLineNamesTheRouteNotThePathSoIDsInURLsStayOutOfLogs(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&logs)
	t.Cleanup(func() { log.Logger = previous })

	r := chi.NewRouter()
	r.Use(ZeroLogger)
	r.Get("/c/{session}", func(w http.ResponseWriter, r *http.Request) {
		log.Ctx(r.Context()).Info().Msg("inside")
	})
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/c/cs_live_secret123", nil))
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/nothing/cs_live_secret456", nil))

	require.Contains(t, logs.String(), `"route":"/c/{session}"`)
	require.NotContains(t, logs.String(), "cs_live_secret", "a checkout session id in a URL works like a password")
}

func TestTracesKeepTheRouteAndNotThePath(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	r := chi.NewRouter()
	r.Use(ZeroLogger)
	r.Get("/c/{session}", func(http.ResponseWriter, *http.Request) {})
	h := otelhttp.NewHandler(r, "http", otelhttp.WithTracerProvider(provider))

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/c/cs_live_secret123", nil))

	attrs := map[string]string{}
	for _, a := range spans.Ended()[0].Attributes() {
		attrs[string(a.Key)] = a.Value.String()
	}
	require.Equal(t, "/c/{session}", attrs["http.route"])
	require.Equal(t, "REDACTED", attrs["url.path"])
	for key, value := range attrs {
		require.NotContains(t, value, "cs_live_secret", "the span attribute %s carries the session id", key)
	}
}
