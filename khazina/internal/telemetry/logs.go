package telemetry

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"
)

var severities = map[string]otellog.Severity{
	"trace": otellog.SeverityTrace,
	"debug": otellog.SeverityDebug,
	"info":  otellog.SeverityInfo,
	"warn":  otellog.SeverityWarn,
	"error": otellog.SeverityError,
	"fatal": otellog.SeverityFatal,
	"panic": otellog.SeverityFatal4,
}

type logWriter struct {
	logger otellog.Logger
}

func (t *Telemetry) LogOutput(stdout io.Writer) io.Writer {
	if t.logs == nil {
		return stdout
	}
	return io.MultiWriter(stdout, logWriter{logger: t.logs})
}

func (w logWriter) Write(line []byte) (int, error) {
	var fields map[string]any
	if err := json.Unmarshal(line, &fields); err != nil {
		return len(line), nil
	}
	var rec otellog.Record
	rec.SetObservedTimestamp(time.Now())
	var ids lineIDs
	for key, value := range fields {
		if s, ok := value.(string); ok && ids.apply(&rec, key, s) {
			continue
		}
		rec.AddAttributes(attribute.KeyValue{Key: attribute.Key(key), Value: valueOf(value)})
	}
	w.logger.Emit(ids.context(), rec)
	return len(line), nil
}

type lineIDs struct {
	trace trace.TraceID
	span  trace.SpanID
}

func (ids *lineIDs) apply(rec *otellog.Record, key, value string) bool {
	switch key {
	case "time":
		if at, err := time.Parse(time.RFC3339Nano, value); err == nil {
			rec.SetTimestamp(at)
		}
	case "level":
		rec.SetSeverityText(value)
		rec.SetSeverity(severities[value])
	case "message":
		rec.SetBody(attribute.StringValue(value))
	case "trace_id":
		ids.trace, _ = trace.TraceIDFromHex(value)
	case "span_id":
		ids.span, _ = trace.SpanIDFromHex(value)
	default:
		return false
	}
	return true
}

func (ids lineIDs) context() context.Context {
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: ids.trace, SpanID: ids.span, TraceFlags: trace.FlagsSampled, Remote: true})
	if !sc.IsValid() {
		return context.Background()
	}
	return trace.ContextWithSpanContext(context.Background(), sc)
}

func valueOf(v any) attribute.Value {
	switch x := v.(type) {
	case string:
		return attribute.StringValue(x)
	case bool:
		return attribute.BoolValue(x)
	case float64:
		if x == float64(int64(x)) {
			return attribute.Int64Value(int64(x))
		}
		return attribute.Float64Value(x)
	case nil:
		return attribute.StringValue("")
	default:
		raw, err := json.Marshal(x)
		if err != nil {
			return attribute.StringValue(strconv.Quote(err.Error()))
		}
		return attribute.StringValue(string(raw))
	}
}
