package rpc

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/transport/middleware"
)

func TestACrashOnTheAPIStillAnswersTheErrorBody(t *testing.T) {
	crash := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("a bug") })
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/paymentIntents", nil)
	req.Header.Set("Accept-Language", "ar")
	middleware.Language(middleware.RecoverWith(Internal)(crash)).ServeHTTP(rec, req)

	require.Equal(t, http.StatusInternalServerError, rec.Code)
	require.JSONEq(t, `{"error":{"code":500,"message":"Something went wrong on our side.","status":"INTERNAL","details":[
		{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"INTERNAL","domain":"fidraq.com"},
		{"@type":"type.googleapis.com/google.rpc.LocalizedMessage","locale":"ar","message":"حدث خطأ من جهتنا."}
	]}}`, rec.Body.String())
}
