package alerts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/telemetry"
)

func TestRaiseLogsWithTheCallersFields(t *testing.T) {
	var logs bytes.Buffer
	ctx := zerolog.New(&logs).WithContext(context.Background())
	ctx = WithFields(ctx, map[string]string{"attempt_id": "att_1", "status": "capturing"})

	Raise(ctx, Alert{Kind: GatewayUnexpected, Message: "odd answer", Fields: map[string]string{"status": "processing"}, Err: errors.New("boom")})

	require.Contains(t, logs.String(), `"level":"error"`)
	require.Contains(t, logs.String(), `"alert":"gateway_unexpected"`)
	require.Contains(t, logs.String(), `"attempt_id":"att_1"`)
	require.Contains(t, logs.String(), `"status":"processing"`, "the alert's own field wins over the caller's")
	require.Contains(t, logs.String(), `"error":"boom"`)
}

func TestEveryKindIsCountedFromZeroSoTheFirstAlertAfterAStartPages(t *testing.T) {
	for _, k := range []string{"OTEL_TRACES_EXPORTER", "OTEL_METRICS_EXPORTER", "OTEL_LOGS_EXPORTER", "OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT"} {
		t.Setenv(k, "")
	}
	ctx := zerolog.Nop().WithContext(context.Background())
	tel, err := telemetry.Setup(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, tel.Shutdown(context.Background())) })
	scrape := func() string {
		rec := httptest.NewRecorder()
		tel.Metrics.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		return rec.Body.String()
	}
	count := func(body string, kind Kind) string {
		m := regexp.MustCompile(fmt.Sprintf(`(?m)^fidraq_alerts_total\{[^}]*kind="%s"[^}]*\} (\S+)$`, kind)).FindStringSubmatch(body)
		if m == nil {
			return "missing"
		}
		return m[1]
	}

	CountFromZero(ctx)

	body := scrape()
	for _, kind := range kinds {
		require.Equal(t, "0", count(body, kind), "%s must be exported at 0 before it ever happens, or a rule on its increase never sees the first one", kind)
	}

	Raise(ctx, Alert{Kind: CaptureAfterEnd, Message: "paid twice"})

	body = scrape()
	require.Equal(t, "1", count(body, CaptureAfterEnd))
	require.Equal(t, "0", count(body, CaptureUnresolved))
}

func TestEveryKindIsInTheListThatIsCountedFromZero(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "alerts.go", nil, 0)
	require.NoError(t, err)
	declared := map[Kind]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		if typ, ok := spec.Type.(*ast.Ident); !ok || typ.Name != "Kind" {
			return true
		}
		for _, v := range spec.Values {
			lit, ok := v.(*ast.BasicLit)
			require.True(t, ok)
			value, err := strconv.Unquote(lit.Value)
			require.NoError(t, err)
			declared[Kind(value)] = true
		}
		return true
	})
	listed := map[Kind]bool{}
	for _, kind := range kinds {
		listed[kind] = true
	}
	require.NotEmpty(t, declared)
	require.Equal(t, declared, listed, "every Kind constant must be in kinds, so it is counted from zero")
}

func TestTheChartsRulePagesOnTheMetricKhazinaExports(t *testing.T) {
	rules, err := os.ReadFile("../../../deploy/helm/fidraq/templates/monitoring.yaml")
	require.NoError(t, err)
	require.Contains(t, string(rules), "increase(fidraq_alerts_total{", "the FidraqAlert rule must read the counter this package exports")
}
