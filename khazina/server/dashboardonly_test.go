package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	developerpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1"
	gatewaypbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/gateway/v1"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
)

func TestBankRequestsAreReadInTheDashboardOnly(t *testing.T) {
	a := newAPI(t, 1000)
	secret := a.key(developerpbv1.Environment_TEST)
	key := bearer(secret)
	cs := a.session()
	intentID, err := publicid.Decode(publicid.Intent, cs.PaymentIntent.Id)
	require.NoError(t, err)
	sent := `{"order":"1042"}`
	logged, err := a.q.StartGatewayRequest(a.ctx, store.StartGatewayRequestParams{
		AccountID: a.account.ID, Environment: store.EnvironmentTest, GatewayID: a.gateway.ID, PaymentIntentID: &intentID,
		Method: http.MethodPut, URL: "https://gateway.example.com/orders/1042", RequestHeaders: "Authorization: [redacted]", RequestBody: &sent,
	})
	require.NoError(t, err)

	list := &gatewaypbv1.ListGatewayRequestsRequest{PaymentIntentId: cs.PaymentIntent.Id}
	got, err := a.requests.ListGatewayRequests(a.asMerchant(), list)
	require.NoError(t, err)
	require.Len(t, got.GatewayRequests, 1)
	require.Equal(t, publicid.Encode(publicid.GatewayRequest, logged), got.GatewayRequests[0].Id)
	require.Equal(t, http.MethodPut, got.GatewayRequests[0].HttpMethod)
	require.Equal(t, sent, got.GatewayRequests[0].RequestBody)
	require.Nil(t, got.GatewayRequests[0].FinishTime, "the gateway has not answered this one")

	member := a.as(a.signIn("member@example.com"))
	a.join("member@example.com", a.account.OrganizationID, "member")
	_, err = a.requests.ListGatewayRequests(member, list)
	require.Equal(t, "ROLE_NOT_ALLOWED", explain(t, err).reason, "only owners and admins read what went to the bank")
	_, err = a.requests.ListGatewayRequests(a.stranger(), list)
	require.Equal(t, "NOT_FOUND", explain(t, err).reason)
	_, err = a.requests.ListGatewayRequests(withKey(a.ctx, secret), list)
	require.Equal(t, connect.CodeUnauthenticated, explain(t, err).code, "an API key is not a sign-in")

	attempts := a.rest(http.MethodGet, "/v1/paymentIntents/"+cs.PaymentIntent.Id+"/attempts", key, "")
	require.Equal(t, http.StatusOK, attempts.status, "the key reads the payment itself")
	for _, path := range []string{
		"/v1/paymentIntents/" + cs.PaymentIntent.Id + "/gatewayRequests",
		"/dashboard/v1/paymentIntents/" + cs.PaymentIntent.Id + "/gatewayRequests",
		"/v1/dashboard/v1/paymentIntents/" + cs.PaymentIntent.Id + "/gatewayRequests",
	} {
		missing := a.rest(http.MethodGet, path, key, "")
		require.Equal(t, http.StatusNotFound, missing.status, path)
		require.NotEqual(t, "DASHBOARD_ONLY", missing.problem().reason, "%s: the API has no such address, so it never says the dashboard has one", path)
		if strings.HasPrefix(path, "/v1/") {
			require.Equal(t, "NOT_FOUND", missing.problem().reason, path)
		}
	}

	h := a.split()
	call := func(host, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"paymentIntentId":"`+cs.PaymentIntent.Id+`"}`))
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+secret)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	read := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "api.fidraq.test"
		req.Header.Set("Authorization", "Bearer "+secret)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	require.Equal(t, http.StatusOK, read("/v1/paymentIntents/"+cs.PaymentIntent.Id+"/attempts").Code, "the same key reaches a method the API host does have")
	gone := read("/v1/paymentIntents/" + cs.PaymentIntent.Id + "/gatewayRequests")
	require.Equal(t, http.StatusNotFound, gone.Code)
	require.JSONEq(t, `{"code":404,"status":"NOT_FOUND"}`, codeAndStatus(t, gone.Body.Bytes()))
	const inDashboard = "/fidraq.dashboard.gateway.v1.GatewayRequestService/ListGatewayRequests"
	for _, path := range []string{inDashboard, "/api" + inDashboard} {
		answer := call("api.fidraq.test", path)
		require.Equal(t, http.StatusNotFound, answer.Code, path)
		require.NotContains(t, answer.Body.String(), "DASHBOARD_ONLY", path)
	}
	overConnect := call("api.fidraq.test", "/fidraq.payments.v1.PaymentIntentService/ListGatewayRequests")
	require.Equal(t, http.StatusNotFound, overConnect.Code, "the payment service has no such method, and the API host takes no Connect call")
	require.NotContains(t, overConnect.Body.String(), "DASHBOARD_ONLY")
	require.Equal(t, http.StatusUnauthorized, call("dashboard.fidraq.test", "/api"+inDashboard).Code)
}

func TestTheAttentionFilterIsTheDashboardsOwn(t *testing.T) {
	a := newAPI(t, 1000)
	secret := a.key(developerpbv1.Environment_TEST)
	key := bearer(secret)
	declined := a.session()
	a.pay(declined, "tok-declined", gatewaytest.Decline)
	a.session()

	all, err := a.intents.ListPaymentIntents(a.asMerchant(), &paymentspbv1.ListPaymentIntentsRequest{AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST})
	require.NoError(t, err)
	require.Len(t, all.PaymentIntents, 2)
	needy, err := a.intents.ListPaymentIntents(a.asMerchant(), &paymentspbv1.ListPaymentIntentsRequest{AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, NeedsAttention: true})
	require.NoError(t, err)
	require.Len(t, needy.PaymentIntents, 1)
	require.Equal(t, declined.PaymentIntent.Id, needy.PaymentIntents[0].Id)

	for _, query := range []string{"needsAttention=true", "needs_attention=true"} {
		refused := a.rest(http.MethodGet, "/v1/paymentIntents?"+query, key, "")
		require.Equal(t, http.StatusBadRequest, refused.status, query)
		require.Equal(t, "FIELD_UNKNOWN", refused.problem().reason, "%s: for a key the filter does not exist, like any other name the API does not have", query)
		require.Equal(t, "needs_attention", refused.problem().field)
	}
	typo := a.rest(http.MethodGet, "/v1/paymentIntents?needsAttentio=true", key, "")
	require.Equal(t, http.StatusBadRequest, typo.status)
	require.Equal(t, "FIELD_UNKNOWN", typo.problem().reason, "a name the API never had is refused the same way")
	_, err = a.server().intents.ListPaymentIntents(withKey(a.ctx, secret), &paymentspbv1.ListPaymentIntentsRequest{NeedsAttention: true})
	require.Equal(t, "FIELD_UNKNOWN", explain(t, err).reason)

	for _, path := range []string{"/v1/paymentIntents", "/v1/paymentIntents?needsAttention=false"} {
		listed := a.rest(http.MethodGet, path, key, "")
		require.Equal(t, http.StatusOK, listed.status, path)
		require.Len(t, listed.body["paymentIntents"], 2, "%s: with the filter off or left out a key lists every payment", path)
	}
}

func codeAndStatus(t *testing.T, body []byte) string {
	t.Helper()
	var answer struct {
		Error struct {
			Code   int    `json:"code"`
			Status string `json:"status"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(body, &answer))
	out, err := json.Marshal(answer.Error)
	require.NoError(t, err)
	return string(out)
}
