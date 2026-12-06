package telemetry

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	sdklog "go.opentelemetry.io/otel/sdk/log"
)

type kept struct{ records []sdklog.Record }

func (k *kept) OnEmit(_ context.Context, r *sdklog.Record) error {
	k.records = append(k.records, r.Clone())
	return nil
}
func (*kept) Enabled(context.Context, sdklog.EnabledParameters) bool { return true }
func (*kept) Shutdown(context.Context) error                         { return nil }
func (*kept) ForceFlush(context.Context) error                       { return nil }

func TestALogLineArrivesAsARecordLinkedToItsTrace(t *testing.T) {
	k := &kept{}
	w := logWriter{logger: sdklog.NewLoggerProvider(sdklog.WithProcessor(k)).Logger("test")}

	line := `{"level":"error","time":"2026-12-06T12:00:00Z","trace_id":"4bf92f3577b34da6a3ce929d0e0e4736","span_id":"00f067aa0ba902b7","alert":"capture_unresolved","job_id":42,"message":"still capturing"}` + "\n"
	n, err := w.Write([]byte(line))

	require.NoError(t, err)
	require.Equal(t, len(line), n)
	require.Len(t, k.records, 1)
	r := k.records[0]
	require.Equal(t, otellog.SeverityError, r.Severity())
	require.Equal(t, "still capturing", r.Body().AsString())
	require.Equal(t, "4bf92f3577b34da6a3ce929d0e0e4736", r.TraceID().String())
	require.Equal(t, "00f067aa0ba902b7", r.SpanID().String())
	require.Equal(t, "2026-12-06T12:00:00Z", r.Timestamp().UTC().Format("2006-01-02T15:04:05Z"))
	attrs := map[string]attribute.Value{}
	r.WalkAttributes(func(kv attribute.KeyValue) bool {
		attrs[string(kv.Key)] = kv.Value
		return true
	})
	require.Equal(t, "capture_unresolved", attrs["alert"].AsString())
	require.Equal(t, int64(42), attrs["job_id"].AsInt64())
	require.NotContains(t, attrs, "trace_id", "the ids live on the record, not as attributes")
}

func TestLogsArePushedOnlyWhenAskedForByName(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	t.Setenv("OTEL_TRACES_EXPORTER", "none")
	t.Setenv("OTEL_METRICS_EXPORTER", "none")
	t.Setenv("OTEL_LOGS_EXPORTER", "")
	tel, err := Setup(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, tel.Shutdown(context.Background())) })
	require.Nil(t, tel.logs, "an endpoint set for traces does not double every log line in an agent's Loki")
}
