package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEveryResponseNamesItsRequestSoAMerchantCanQuoteIt(t *testing.T) {
	a := newAPI(t, 100)
	h := a.split()
	cases := []struct {
		name, method, host, path string
		status                   int
	}{
		{"a Connect call", http.MethodPost, "checkout.fidraq.test", "/fidraq.checkout.v1.CheckoutService/GetCheckout", http.StatusUnauthorized},
		{"a REST call", http.MethodGet, "api.fidraq.test", "/v1/checkoutSessions", http.StatusUnauthorized},
		{"a REST route that does not exist", http.MethodGet, "api.fidraq.test", "/v1/nothing", http.StatusNotFound},
		{"an unknown host", http.MethodGet, "elsewhere.test", "/v1/checkoutSessions", http.StatusNotFound},
		{"a checkout file", http.MethodGet, "checkout.fidraq.test", "/assets/v1/fidraq.js", http.StatusOK},
	}
	seen := map[string]bool{}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body := ""
			if c.method == http.MethodPost {
				body = "{}"
			}
			req := httptest.NewRequest(c.method, c.path, strings.NewReader(body))
			req.Host = c.host
			if c.method == http.MethodPost {
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			require.Equal(t, c.status, rec.Code)
			id := rec.Header().Get("Request-Id")
			require.Regexp(t, `^req_[0-9A-Za-z]{22}$`, id)
			require.False(t, seen[id], "every request gets its own id")
			seen[id] = true
		})
	}
}

func TestABrowserOnAnotherSiteCanReadTheRequestID(t *testing.T) {
	a := newAPI(t, 100)
	req := httptest.NewRequest(http.MethodGet, "/v1/checkoutSessions", nil)
	req.Host = "api.fidraq.test"
	req.Header.Set("Origin", "https://shop.example")
	rec := httptest.NewRecorder()

	a.split().ServeHTTP(rec, req)

	require.Equal(t, "*", rec.Header().Get("Access-Control-Allow-Origin"))
	require.Contains(t, rec.Header().Get("Access-Control-Expose-Headers"), "Request-Id")
}
