package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTheAdminPortAnswersProbesMetricsAndProfiles(t *testing.T) {
	metrics := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("fidraq_payments_attempts_total 1\n"))
	})
	ready := &readiness{}
	admin := adminHandler(metrics, ready)
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		admin.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}

	require.Equal(t, http.StatusOK, get("/livez").Code)
	require.Equal(t, http.StatusServiceUnavailable, get("/readyz").Code, "not ready before serving starts")
	ready.serving.Store(true)
	require.Equal(t, http.StatusOK, get("/readyz").Code)
	require.Contains(t, get("/metrics").Body.String(), "fidraq_payments_attempts_total")
	require.Equal(t, http.StatusOK, get("/debug/pprof/").Code)
	require.Equal(t, http.StatusOK, get("/debug/pprof/heap").Code)
	require.Equal(t, http.StatusNotFound, get("/api").Code)

	ready.serving.Store(false)
	require.Equal(t, http.StatusServiceUnavailable, get("/readyz").Code, "not ready once shutdown begins")
}

func TestTheChartsProbesOnlyAskTheAdminPortWhichNeverTouchesTheDatabase(t *testing.T) {
	chart, err := os.ReadFile("../../deploy/helm/fidraq/templates/khazina.yaml")
	require.NoError(t, err)
	probes := regexp.MustCompile(`(?m)^ +(readiness|liveness|startup)Probe:\n +httpGet:\n +path: (\S+)\n +port: (\S+)\n`).FindAllStringSubmatch(string(chart), -1)
	require.Len(t, probes, 3, "the chart has one container with three probes")
	require.Regexp(t, `- name: admin\n +containerPort: 9464\n`, string(chart), "the admin port is the one ADMIN_ADDR listens on")
	asked := map[string]string{}
	for _, probe := range probes {
		asked[probe[1]] = probe[3] + probe[2]
	}
	require.Equal(t, map[string]string{"readiness": "admin/readyz", "liveness": "admin/livez", "startup": "admin/livez"}, asked, "a probe that reaches the database would make Kubernetes restart or unroute the API whenever the database is away")
}
