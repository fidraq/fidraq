package payments

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
)

func TestBankCallsCarryNoTraceHeadersAndTheirSpansNoPath(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	t.Cleanup(func() { otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator()) })

	var sent http.Header
	bank := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { sent = r.Header.Clone() }))
	t.Cleanup(bank.Close)
	adapters, err := NewAdapters(AdaptersConfig{EncryptionKey: bytes.Repeat([]byte{1}, 32)})
	require.NoError(t, err)

	ctx, parent := tp.Tracer("test").Start(t.Context(), "capture")
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, bank.URL+"/api/rest/version/100/merchant/SECRETMERCHANT/order/1/transaction/2?token=abc", nil)
	require.NoError(t, err)
	res, err := adapters.transport.RoundTrip(req)
	require.NoError(t, err)
	require.NoError(t, res.Body.Close())
	parent.End()

	require.Empty(t, sent.Get("traceparent"), "our trace ids stay with us")
	require.Empty(t, sent.Get("baggage"))
	var client sdktrace.ReadOnlySpan
	for _, s := range spans.Ended() {
		if s.Name() != "capture" {
			client = s
		}
	}
	require.NotNil(t, client, "the bank call still has its own span")
	urls := map[string]bool{}
	for _, kv := range client.Attributes() {
		if kv.Key == semconv.URLFullKey {
			urls[kv.Value.AsString()] = true
		}
	}
	require.Equal(t, map[string]bool{bank.URL: true}, urls, "only the origin, never the merchant id or query")
}
