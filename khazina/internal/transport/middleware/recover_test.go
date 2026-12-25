package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestAPanicPagesAndEveryLineOfItCarriesTheRequestIDTheCallerGot(t *testing.T) {
	r, logs := requestIDRouter(t, Recover)
	r.Get("/boom", func(http.ResponseWriter, *http.Request) { panic("the gateway client is nil") })
	res := httptest.NewRecorder()

	r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/boom", nil))

	require.Equal(t, http.StatusInternalServerError, res.Code)
	id := res.Header().Get("Request-Id")
	require.NotEmpty(t, id)
	lines := accessLines(t, logs)
	require.Len(t, lines, 2, "the alert and the access line")
	require.Equal(t, "internal_error", lines[0]["alert"])
	require.Contains(t, lines[0]["stack"], "recover_test.go")
	require.Equal(t, float64(http.StatusInternalServerError), lines[1]["status"])
	for _, line := range lines {
		require.Equal(t, id, line["req_id"])
	}
}

func TestAnAbortedRequestIsLeftToTheServer(t *testing.T) {
	r := chi.NewRouter()
	r.Use(Recover)
	r.Get("/abort", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })

	require.PanicsWithValue(t, http.ErrAbortHandler, func() {
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort", nil))
	})
}

func TestTheSpanCarriesTheRequestID(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)).Tracer("test")
	r, _ := requestIDRouter(t)
	ctx, span := tracer.Start(t.Context(), "http")
	res := httptest.NewRecorder()

	r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/things", nil).WithContext(ctx))
	span.End()

	attrs := map[string]string{}
	for _, a := range spans.Ended()[0].Attributes() {
		attrs[string(a.Key)] = a.Value.String()
	}
	require.Equal(t, res.Header().Get("Request-Id"), attrs["fidraq.request_id"])
}
