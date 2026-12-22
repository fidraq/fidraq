package server

import (
	"net/http"
	"net/http/httptest"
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
