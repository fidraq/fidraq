package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/config"
)

func (a *api) split() http.Handler {
	deps := *a.deps
	deps.hosts = config.Hosts{API: "api.fidraq.test", Checkout: "checkout.fidraq.test", Dashboard: "dashboard.fidraq.test", DashboardOrigin: dashboardOrigin}
	return BuildRouter(&deps)
}

func status(t *testing.T, h http.Handler, method, host, path string) int {
	t.Helper()
	body := ""
	if method == http.MethodPost {
		body = "{}"
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = host
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestEachHostServesOnlyItsOwnSide(t *testing.T) {
	a := newAPI(t, 100)
	h := a.split()
	const (
		script    = "/assets/v1/fidraq.js"
		checkout  = "/fidraq.checkout.v1.CheckoutService/GetCheckout"
		payments  = "/fidraq.payments.v1.PaymentIntentService/ListPaymentIntents"
		dashboard = "/fidraq.dashboard.workspace.v1.WorkspaceService/GetWorkspace"
	)
	onDashboard := func(path string) string { return "/api" + path }

	require.Equal(t, http.StatusOK, status(t, h, http.MethodGet, "checkout.fidraq.test", script))
	require.Equal(t, http.StatusUnauthorized, status(t, h, http.MethodPost, "checkout.fidraq.test", checkout))
	require.Equal(t, http.StatusNotFound, status(t, h, http.MethodPost, "checkout.fidraq.test", payments))
	require.Equal(t, http.StatusNotFound, status(t, h, http.MethodPost, "checkout.fidraq.test", dashboard))

	require.Equal(t, http.StatusUnauthorized, status(t, h, http.MethodGet, "api.fidraq.test", "/v1/paymentIntents"))
	require.Equal(t, http.StatusNotFound, status(t, h, http.MethodPost, "api.fidraq.test", payments), "the API host takes REST only")
	require.Equal(t, http.StatusNotFound, status(t, h, http.MethodPost, "API.Fidraq.test", dashboard))
	require.Equal(t, http.StatusNotFound, status(t, h, http.MethodPost, "api.fidraq.test", onDashboard(dashboard)))

	require.Equal(t, http.StatusUnauthorized, status(t, h, http.MethodPost, "Dashboard.fidraq.test", onDashboard(dashboard)))
	require.Equal(t, http.StatusUnauthorized, status(t, h, http.MethodPost, "dashboard.fidraq.test", onDashboard(payments)))
	require.Equal(t, http.StatusNotFound, status(t, h, http.MethodPost, "dashboard.fidraq.test", dashboard))
	require.Equal(t, http.StatusNotFound, status(t, h, http.MethodPost, "dashboard.fidraq.test", payments))
	require.Equal(t, http.StatusNotFound, status(t, h, http.MethodPost, "dashboard.fidraq.test", onDashboard(checkout)))
	require.Equal(t, http.StatusNotFound, status(t, h, http.MethodGet, "api.fidraq.test", script))
	require.Equal(t, http.StatusNotFound, status(t, h, http.MethodPost, "api.fidraq.test", checkout))

	require.Equal(t, http.StatusNotFound, status(t, h, http.MethodGet, "elsewhere.test", script))
	require.Equal(t, http.StatusNotFound, status(t, h, http.MethodPost, "elsewhere.test", payments))
	require.Equal(t, http.StatusOK, status(t, h, http.MethodGet, "10.0.0.7:8080", "/health"))
}

func TestCheckoutHostShowsItsOwnNotFoundPage(t *testing.T) {
	a := newAPI(t, 100)
	page := func(h http.Handler, host, path, language string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = host
		req.Header.Set("Accept-Language", language)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	english := page(a.split(), "checkout.fidraq.test", "/pay/nothing-here", "en")
	require.Equal(t, http.StatusNotFound, english.Code)
	require.Equal(t, "text/html; charset=utf-8", english.Header().Get("Content-Type"))
	require.Contains(t, english.Body.String(), `<html lang="en" dir="ltr">`)
	require.Contains(t, english.Body.String(), `class="fd-stray"`)

	arabic := page(a.split(), "checkout.fidraq.test", "/pay/nothing-here", "ar")
	require.Equal(t, http.StatusNotFound, arabic.Code)
	require.Contains(t, arabic.Body.String(), `<html lang="ar" dir="rtl">`)

	api := page(a.split(), "api.fidraq.test", "/pay/nothing-here", "en")
	require.Equal(t, http.StatusNotFound, api.Code)
	require.NotContains(t, api.Body.String(), "fd-stray", "the API host answers machines, so it never shows a page")
	require.Contains(t, api.Header().Get("Content-Type"), "json")

	withDashboard := *a.deps
	withDashboard.hosts = config.Hosts{API: "api.fidraq.test", Checkout: "pay.fidraq.test", Dashboard: "pay.fidraq.test", DashboardOrigin: "https://pay.fidraq.test"}
	dashboardPage := page(BuildRouter(&withDashboard), "pay.fidraq.test", "/pay/nothing-here", "en")
	require.Equal(t, http.StatusNotFound, dashboardPage.Code)
	require.NotContains(t, dashboardPage.Body.String(), "fd-stray", "a host shared with the dashboard is not the checkout's alone")

	shared := page(BuildRouter(a.deps), "localhost:8080", "/pay/nothing-here", "en")
	require.Equal(t, http.StatusNotFound, shared.Code)
	require.NotContains(t, shared.Body.String(), "fd-stray", "when the API and the checkout share a host, a page for people would answer API calls too")
}

func TestOneHostServesBothSides(t *testing.T) {
	a := newAPI(t, 100)
	h := BuildRouter(a.deps)
	require.Equal(t, http.StatusOK, status(t, h, http.MethodGet, "localhost:8080", "/assets/v1/fidraq.js"))
	require.Equal(t, http.StatusUnauthorized, status(t, h, http.MethodGet, "localhost:8080", "/v1/paymentIntents"))
	require.Equal(t, http.StatusUnauthorized, status(t, h, http.MethodPost, "localhost:8080", "/api/fidraq.payments.v1.PaymentIntentService/ListPaymentIntents"))
	require.Equal(t, http.StatusNotFound, status(t, h, http.MethodPost, "localhost:8080", "/fidraq.payments.v1.PaymentIntentService/ListPaymentIntents"))
}
