package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard"
	developerpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1/paymentsv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

func TestAnAPIErrorIsGooglesHTTPErrorWordForWord(t *testing.T) {
	a := newAPI(t, 1000)
	key := bearer(a.key(developerpbv1.Environment_TEST))

	missing := a.rest(http.MethodGet, "/v1/checkoutSessions/cs_0000000000000000000000", key, "")
	require.Equal(t, http.StatusNotFound, missing.status)
	require.JSONEq(t, `{
		"error": {
			"code": 404,
			"message": "Not found.",
			"status": "NOT_FOUND",
			"details": [
				{"@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": "NOT_FOUND", "domain": "fidraq.com"},
				{"@type": "type.googleapis.com/google.rpc.LocalizedMessage", "locale": "en", "message": "Not found."}
			]
		}
	}`, missing.raw)

	refused := a.rest(http.MethodPost, "/v1/checkoutSessions", key, `{"amount":"1500","currencyCode":"SAR","description":"Order 1042"}`)
	require.Equal(t, http.StatusBadRequest, refused.status)
	const right = `Write the amount with every decimal of SAR, as \"1500.00\". Amounts are in whole units of the currency, never in its smallest unit.`
	require.JSONEq(t, `{
		"error": {
			"code": 400,
			"message": "`+right+`",
			"status": "INVALID_ARGUMENT",
			"details": [
				{"@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": "AMOUNT_NEEDS_MINOR_DIGITS", "domain": "fidraq.com", "metadata": {"currency": "SAR", "expected": "1500.00"}},
				{"@type": "type.googleapis.com/google.rpc.LocalizedMessage", "locale": "en", "message": "`+right+`"},
				{"@type": "type.googleapis.com/google.rpc.BadRequest", "fieldViolations": [{
					"field": "amount",
					"description": "`+right+`",
					"reason": "AMOUNT_NEEDS_MINOR_DIGITS",
					"localizedMessage": {"locale": "en", "message": "`+right+`"}
				}]}
			]
		}
	}`, refused.raw)
}

func TestEveryErrorOfTheAPIHasOneShape(t *testing.T) {
	a := newAPI(t, 1000)
	key := bearer(a.key(developerpbv1.Environment_TEST))
	text := map[string]string{"Authorization": key["Authorization"], "Content-Type": "text/plain"}
	packed := map[string]string{"Authorization": key["Authorization"], "Content-Encoding": "br"}
	hurried := map[string]string{"Authorization": key["Authorization"], "X-Server-Timeout": "soon"}

	for _, c := range []struct {
		name, method, path string
		headers            map[string]string
		body               string
		code               int
		status, reason     string
	}{
		{"no key", http.MethodGet, "/v1/paymentIntents", nil, "", 401, "UNAUTHENTICATED", "API_KEY_REQUIRED"},
		{"a key nobody made", http.MethodGet, "/v1/paymentIntents", bearer("sk_test_" + strings.Repeat("0", 49)), "", 401, "UNAUTHENTICATED", "API_KEY_INVALID"},
		{"a misspelt field", http.MethodPost, "/v1/checkoutSessions", key, `{"amuont":"4.250"}`, 400, "INVALID_ARGUMENT", "FIELD_UNKNOWN"},
		{"a body that is not JSON", http.MethodPost, "/v1/checkoutSessions", key, `{"amount":`, 400, "INVALID_ARGUMENT", "REQUEST_MALFORMED"},
		{"a body of another type", http.MethodPost, "/v1/checkoutSessions", text, `amount=4.250`, 400, "INVALID_ARGUMENT", "REQUEST_MALFORMED"},
		{"an id nothing has", http.MethodGet, "/v1/paymentIntents/pi_0000000000000000000000", key, "", 404, "NOT_FOUND", "NOT_FOUND"},
		{"an unknown address under /v1", http.MethodGet, "/v1/x", nil, "", 404, "NOT_FOUND", "NOT_FOUND"},
		{"the root", http.MethodGet, "/", nil, "", 404, "NOT_FOUND", "NOT_FOUND"},
		{"an unknown address", http.MethodGet, "/nothing-here", nil, "", 404, "NOT_FOUND", "NOT_FOUND"},
		{"a post to the root", http.MethodPost, "/", key, `{}`, 404, "NOT_FOUND", "NOT_FOUND"},
		{"a method the address does not take", http.MethodDelete, "/v1/checkoutSessions", key, "", 405, "UNIMPLEMENTED", "METHOD_NOT_ALLOWED"},
		{"a method the health check does not take", http.MethodPost, "/health", nil, `{}`, 405, "UNIMPLEMENTED", "METHOD_NOT_ALLOWED"},
		{"a doubled slash", http.MethodGet, "/v1//paymentIntents", key, "", 404, "NOT_FOUND", "NOT_FOUND"},
		{"a path with dots", http.MethodGet, "/v1/./paymentIntents", key, "", 404, "NOT_FOUND", "NOT_FOUND"},
		{"a trailing slash", http.MethodPost, "/v1/checkoutSessions/", key, restSession, 405, "UNIMPLEMENTED", "METHOD_NOT_ALLOWED"},
		{"a body packed in a way the API does not read", http.MethodPost, "/v1/checkoutSessions", packed, restSession, 501, "UNIMPLEMENTED", "REQUEST_MALFORMED"},
		{"a timeout that is not a number", http.MethodGet, "/v1/paymentIntents", hurried, "", 400, "INVALID_ARGUMENT", "REQUEST_MALFORMED"},
		{"a Connect call", http.MethodPost, paymentsv1connect.PaymentIntentServiceListPaymentIntentsProcedure, key, `{}`, 404, "NOT_FOUND", "NOT_FOUND"},
	} {
		got := a.rest(c.method, c.path, c.headers, c.body)
		require.Equal(t, c.code, got.status, "%s: %s", c.name, got.raw)
		require.Contains(t, got.header.Get("Content-Type"), "application/json", c.name)
		require.Len(t, got.body, 1, "%s: the body holds the error and nothing else: %s", c.name, got.raw)
		failure, ok := got.body["error"].(map[string]any)
		require.True(t, ok, "%s: %s", c.name, got.raw)
		require.EqualValues(t, c.code, failure["code"], "%s: the code in the body is the HTTP status", c.name)
		require.Equal(t, c.status, failure["status"], c.name)
		require.NotEmpty(t, failure["message"], c.name)
		require.Equal(t, c.reason, got.problem().reason, c.name)
		require.Equal(t, "en", got.problem().locale, "%s: every error has a message for people", c.name)
		if c.code == http.StatusMethodNotAllowed {
			require.NotEmpty(t, got.header.Get("Allow"), "%s: a 405 says which methods the address takes", c.name)
		}
		if c.code == http.StatusUnauthorized {
			require.Equal(t, []string{rpc.KeyChallenge}, got.header.Values("WWW-Authenticate"), "%s: a 401 says how to sign in", c.name)
		} else {
			require.Empty(t, got.header.Values("WWW-Authenticate"), c.name)
		}
	}

	arabic := a.rest(http.MethodGet, "/", map[string]string{"Accept-Language": "ar"}, "")
	require.Equal(t, "ar", arabic.problem().locale)
	require.NotEqual(t, arabic.body["error"].(map[string]any)["message"], arabic.problem().localized, "the message stays English for logs, the detail is for people")
}

func TestTheAPIHostTakesRESTOnlyAndTheDashboardKeepsConnect(t *testing.T) {
	a := newAPI(t, 1000)
	secret := a.key(developerpbv1.Environment_TEST)
	session := a.hostedSession()
	h := a.split()
	call := func(host, method, path, contentType, body string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = host
		req.Header.Set("X-Forwarded-For", "203.0.113.9")
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	list := paymentsv1connect.PaymentIntentServiceListPaymentIntentsProcedure
	get := paymentsv1connect.CheckoutSessionServiceGetCheckoutSessionProcedure

	rest := call("api.fidraq.test", http.MethodGet, "/v1/checkoutSessions/"+session.Id, "", "", bearer(secret))
	require.Equal(t, http.StatusOK, rest.Code, rest.Body.String())

	for name, contentType := range map[string]string{
		"Connect with JSON":     "application/json",
		"Connect with protobuf": "application/proto",
		"gRPC":                  "application/grpc",
		"gRPC-Web":              "application/grpc-web+proto",
	} {
		for _, procedure := range []string{list, get} {
			got := call("api.fidraq.test", http.MethodPost, procedure, contentType, `{"checkoutSessionId":"`+session.Id+`"}`, bearer(secret))
			require.Equal(t, http.StatusNotFound, got.Code, "%s %s: %s", name, procedure, got.Body.String())
			require.JSONEq(t, `{"error":{"code":404,"message":"Not found.","status":"NOT_FOUND","details":[
				{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"NOT_FOUND","domain":"fidraq.com"},
				{"@type":"type.googleapis.com/google.rpc.LocalizedMessage","locale":"en","message":"Not found."}
			]}}`, got.Body.String(), name)
		}
	}
	under := call("api.fidraq.test", http.MethodPost, "/v1"+list, "application/json", `{}`, bearer(secret))
	require.Equal(t, http.StatusNotFound, under.Code, "nor is a Connect path served under /v1")
	for _, contentType := range []string{"application/grpc", "application/grpc-web+proto", "application/connect+json"} {
		framed := call("api.fidraq.test", http.MethodPost, "/v1/checkoutSessions", contentType, "\x00\x00\x00\x00\x02{}", bearer(secret))
		require.Equal(t, http.StatusBadRequest, framed.Code, "%s: a framed message is not JSON, and a REST path reads nothing else: %s", contentType, framed.Body.String())
		require.Contains(t, framed.Header().Get("Content-Type"), "application/json", contentType)
		require.Empty(t, framed.Header().Get("Grpc-Status"), contentType)
		require.Contains(t, framed.Body.String(), `"REQUEST_MALFORMED"`, contentType)
	}
	asked := call("api.fidraq.test", http.MethodGet, get+"?encoding=json&message=%7B%7D", "", "", bearer(secret))
	require.Equal(t, http.StatusNotFound, asked.Code, "a Connect GET is no way in either")

	signedIn := map[string]string{"Cookie": dashboard.SessionCookie + "=" + a.login, "Origin": dashboardOrigin}
	onDashboard := call("dashboard.fidraq.test", http.MethodPost, dashboardAPIPath+get, "application/json", `{"checkoutSessionId":"`+session.Id+`"}`, signedIn)
	require.Equal(t, http.StatusOK, onDashboard.Code, onDashboard.Body.String())
	require.Contains(t, onDashboard.Body.String(), `"id":"`+session.Id+`"`)
	stranger := call("dashboard.fidraq.test", http.MethodPost, dashboardAPIPath+get, "application/json", `{}`, nil)
	require.Equal(t, http.StatusUnauthorized, stranger.Code)
	require.Contains(t, stranger.Body.String(), `"code":"unauthenticated"`, "the dashboard speaks Connect, with Connect's own error")
	require.Empty(t, stranger.Header().Get("WWW-Authenticate"), "the dashboard signs in with a cookie, never a bearer key")

	one := BuildRouter(a.deps)
	h = one
	require.Equal(t, http.StatusNotFound, call("localhost:8080", http.MethodPost, list, "application/json", `{}`, bearer(secret)).Code)
	require.Equal(t, http.StatusOK, call("localhost:8080", http.MethodGet, "/v1/paymentIntents", "", "", bearer(secret)).Code)
	require.Equal(t, http.StatusOK, call("localhost:8080", http.MethodPost, dashboardAPIPath+get, "application/json", `{"checkoutSessionId":"`+session.Id+`"}`, signedIn).Code)
}

func TestEnumValuesNeverRepeatTheirEnumsName(t *testing.T) {
	snake := func(name protoreflect.Name) string {
		var out []rune
		for i, r := range string(name) {
			if unicode.IsUpper(r) && i > 0 {
				out = append(out, '_')
			}
			out = append(out, unicode.ToUpper(r))
		}
		return string(out)
	}
	var check func(enums protoreflect.EnumDescriptors, messages protoreflect.MessageDescriptors)
	checked := 0
	check = func(enums protoreflect.EnumDescriptors, messages protoreflect.MessageDescriptors) {
		for i := range enums.Len() {
			e := enums.Get(i)
			prefix := snake(e.Name()) + "_"
			values := e.Values()
			for j := range values.Len() {
				v := values.Get(j)
				if v.Number() == 0 {
					require.Equal(t, prefix+"UNSPECIFIED", string(v.Name()), "%s: the zero value alone carries the enum's name", e.FullName())
					continue
				}
				require.False(t, strings.HasPrefix(string(v.Name()), prefix), "%s: write %s as %s, so JSON reads \"OPEN\" and not \"STATE_OPEN\"", e.FullName(), v.Name(), strings.TrimPrefix(string(v.Name()), prefix))
				checked++
			}
		}
		for i := range messages.Len() {
			check(messages.Get(i).Enums(), messages.Get(i).Messages())
		}
	}
	protoregistry.GlobalFiles.RangeFiles(func(f protoreflect.FileDescriptor) bool {
		if strings.HasPrefix(f.Path(), "fidraq/") {
			check(f.Enums(), f.Messages())
		}
		return true
	})
	require.Greater(t, checked, 50, "the protos of every API are linked into this test")
}

func TestTheKeyChallengeIsTheOneTheDocsPromise(t *testing.T) {
	require.Equal(t, `Bearer realm="Fidraq API"`, rpc.KeyChallenge)

	a := newAPI(t, 1000)
	health := a.rest(http.MethodPost, "/health", nil, `{}`)
	require.Equal(t, "GET", health.header.Get("Allow"))
	notice := a.rest(http.MethodPost, "/v1/gateways/gw_0000000000000000000000/notifications", map[string]string{"Authorization": "Bearer wrong"}, `{}`)
	require.Empty(t, notice.header.Get("WWW-Authenticate"), "the gateway's address takes no API key, so it never asks for one")
}
