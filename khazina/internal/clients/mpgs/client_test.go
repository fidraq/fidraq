package mpgs_test

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs"
)

type seen struct {
	method string
	path   string
	auth   string
	ctype  string
	body   string
}

func server(t *testing.T, status int, answer string) (*mpgs.Client, *seen) {
	t.Helper()
	got := &seen{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*got = seen{method: r.Method, path: r.URL.EscapedPath(), auth: r.Header.Get("Authorization"), ctype: r.Header.Get("Content-Type"), body: string(b)}
		rw.WriteHeader(status)
		_, _ = rw.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	c, err := mpgs.New(mpgs.Config{Host: strings.TrimPrefix(srv.URL, "https://"), MerchantID: "TEST 1", Password: "pw"}, srv.Client())
	require.NoError(t, err)
	return c, got
}

func TestClientSendsAnAuthenticatedJSONRequest(t *testing.T) {
	c, got := server(t, http.StatusCreated, `{"result":"SUCCESS","order":{"id":"o/1","amount":1.0,"totalCapturedAmount":1.250}}`)

	r, err := c.Pay(context.Background(), "o/1", "capture", mpgs.PayRequest{Order: mpgs.OrderRequest{Amount: "1.250", Currency: "BHD"}})
	require.NoError(t, err)

	require.Equal(t, http.MethodPut, got.method)
	require.Equal(t, "/api/rest/version/100/merchant/TEST%201/order/o%2F1/transaction/capture", got.path)
	require.Equal(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("merchant.TEST 1:pw")), got.auth)
	require.Equal(t, "application/json", got.ctype)
	require.JSONEq(t, `{"apiOperation":"PAY","authentication":{"transactionId":""},"device":{},"order":{"amount":"1.250","currency":"BHD"},"session":{"id":""}}`, got.body)
	require.Equal(t, "1.0", r.Order.Amount.String())
	require.Equal(t, "1.250", r.Order.TotalCapturedAmount.String())
}

func TestClientReadsWithoutABody(t *testing.T) {
	c, got := server(t, http.StatusOK, `{"result":"SUCCESS"}`)

	_, err := c.RetrieveTransaction(context.Background(), "o1", "capture")
	require.NoError(t, err)

	require.Equal(t, http.MethodGet, got.method)
	require.Empty(t, got.body)
	require.Empty(t, got.ctype)
}

func TestClientReturnsMPGSErrors(t *testing.T) {
	c, _ := server(t, http.StatusBadRequest, `{"result":"ERROR","error":{"cause":"SERVER_FAILED","explanation":"boom","supportCode":"S-1"}}`)

	_, err := c.RetrieveTransaction(context.Background(), "o1", "capture")

	var apiErr *mpgs.APIError
	require.ErrorAs(t, err, &apiErr)
	require.Equal(t, http.StatusBadRequest, apiErr.HTTPStatus)
	require.Equal(t, "SERVER_FAILED", apiErr.Cause)
	require.Equal(t, "S-1", apiErr.SupportCode)
	require.False(t, apiErr.InvalidRequest())
	require.Contains(t, err.Error(), "support code S-1")
}

func TestClientRefusesAnswersItCannotRead(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"html error page":       {http.StatusBadGateway, "<html>502</html>"},
		"failure without error": {http.StatusInternalServerError, `{"result":"FAILURE"}`},
		"empty":                 {http.StatusOK, ""},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := server(t, tc.status, tc.body)
			_, err := c.RetrieveTransaction(context.Background(), "o1", "capture")
			require.ErrorIs(t, err, mpgs.ErrUnreadableAnswer)
		})
	}
}

func TestClientPassesTransportErrorsThrough(t *testing.T) {
	c, _ := server(t, http.StatusOK, `{}`)
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()

	_, err := c.RetrieveTransaction(ctx, "o1", "capture")

	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestClientRefusesAnEmptyPathSegment(t *testing.T) {
	c, got := server(t, http.StatusOK, `{}`)

	_, err := c.RetrieveTransaction(context.Background(), "", "capture")

	require.Error(t, err)
	require.Empty(t, got.method)
}

func TestClientNeedsABareHostAndCredentials(t *testing.T) {
	for _, cfg := range []mpgs.Config{
		{Host: "https://credimax.gateway.mastercard.com", MerchantID: "m", Password: "p"},
		{Host: "credimax.gateway.mastercard.com/api", MerchantID: "m", Password: "p"},
		{Host: "user@credimax.gateway.mastercard.com", MerchantID: "m", Password: "p"},
		{Host: "credimax.gateway.mastercard.com", Password: "p"},
		{Host: "credimax.gateway.mastercard.com", MerchantID: "m"},
	} {
		_, err := mpgs.New(cfg, http.DefaultClient)
		require.Error(t, err, cfg.Host)
	}
	c, err := mpgs.New(mpgs.Config{Host: "credimax.gateway.mastercard.com", MerchantID: "TEST1", Password: "p"}, http.DefaultClient)
	require.NoError(t, err)
	require.Equal(t, "https://credimax.gateway.mastercard.com/form/version/100/merchant/TEST1/session.js", c.SessionScriptURL())
}

func TestAPIErrorIsAnError(t *testing.T) {
	var err error = &mpgs.APIError{Cause: "INVALID_REQUEST", HTTPStatus: 401, Explanation: "Invalid credentials."}
	var apiErr *mpgs.APIError
	require.True(t, errors.As(err, &apiErr))
	require.True(t, apiErr.InvalidRequest())
}
