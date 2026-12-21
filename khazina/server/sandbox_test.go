//go:build sandbox

package server

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs/mpgstest"
	checkoutpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/checkout/v1"
	gatewaypbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/gateway/v1"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
)

func TestSandboxAPaymentThroughTheAPI(t *testing.T) {
	cfg := mpgstest.Config(t)
	a := build(t, 30)

	connected, err := a.gateways.CreateGateway(a.asMerchant(), &gatewaypbv1.CreateGatewayRequest{
		AccountId:   a.accountID(),
		Environment: gatewaypbv1.Environment_ENVIRONMENT_TEST,
		DisplayName: "Credimax sandbox",
		Credentials: &gatewaypbv1.CreateGatewayRequest_Mpgs{Mpgs: &gatewaypbv1.MpgsCredentials{Host: cfg.Host, MerchantId: cfg.MerchantID, Password: cfg.Password}},
	})
	require.NoError(t, err)
	require.Contains(t, connected.Capabilities.CurrencyCodes, "BHD")
	require.True(t, connected.PasswordSet)
	_, err = a.gateways.ActivateGateway(a.asMerchant(), &gatewaypbv1.ActivateGatewayRequest{GatewayId: connected.Id})
	require.NoError(t, err)

	created, err := a.sessions.CreateCheckoutSession(a.asMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{
		AccountId:    a.accountID(),
		Environment:  paymentspbv1.Environment_ENVIRONMENT_TEST,
		Amount:       "1.250",
		CurrencyCode: "BHD",
		Description:  "Sandbox order",
		Ttl:          durationpb.New(time.Hour),
	})
	require.NoError(t, err)
	cs := created
	customer := with(a.ctx, map[string]string{
		"Authorization":   "Bearer " + a.secretOf(cs),
		"X-Forwarded-For": mpgstest.PublicIP,
		"User-Agent":      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
	})

	prepared, err := a.checkout.PrepareMethod(customer, &checkoutpbv1.PrepareMethodRequest{CheckoutSessionId: cs.Id, Method: checkoutpbv1.PaymentMethod_PAYMENT_METHOD_CARD})
	require.NoError(t, err)
	token := prepared.GetCard().GetMpgsHostedSession().GetSessionId()
	require.NotEmpty(t, token)
	require.NoError(t, mpgstest.FillCard(a.ctx, cfg, token, mpgstest.FrictionlessCard, mpgstest.Approved))

	paid, err := a.checkout.CreateAttempt(customer, &checkoutpbv1.CreateAttemptRequest{
		PaymentIntentId: cs.PaymentIntent.Id,
		IdempotencyKey:  uuid.NewString(),
		Browser:         &checkoutpbv1.BrowserDetails{AcceptHeader: "text/html", LanguageCode: "en-US", ScreenWidth: 1920, ScreenHeight: 1080, ColorDepth: 24, TimeZoneOffset: -180},
		Method:          &checkoutpbv1.CreateAttemptRequest_Card{Card: &checkoutpbv1.CardInput{Source: &checkoutpbv1.CardInput_Token{Token: token}}},
		Customer:        &checkoutpbv1.CustomerDetails{Name: "Faisal Alqahtani", Email: "faisal@example.com"},
	})
	require.NoError(t, err)
	if check := paid.GetNextAction().GetDeviceCheck(); check != nil {
		_, err = mpgstest.DeviceCheck(a.ctx, check.Url, check.Fields)
		require.NoError(t, err)
		paid, err = a.checkout.ContinueAttempt(customer, &checkoutpbv1.ContinueAttemptRequest{AttemptId: paid.Id})
		require.NoError(t, err)
	}
	require.Equal(t, checkoutpbv1.Attempt_STATE_SUCCEEDED, paid.State, "failure %q", paid.FailureCode)
	require.Equal(t, "2346", paid.PaymentMethodDetails.GetCard().Last4)

	intent, err := a.intents.GetPaymentIntent(a.asMerchant(), &paymentspbv1.GetPaymentIntentRequest{PaymentIntentId: cs.PaymentIntent.Id})
	require.NoError(t, err)
	require.Equal(t, paymentspbv1.PaymentIntent_STATE_SUCCEEDED, intent.State)

	requests, err := a.intents.ListGatewayRequests(a.asMerchant(), &paymentspbv1.ListGatewayRequestsRequest{PaymentIntentId: cs.PaymentIntent.Id, PageSize: 2})
	require.NoError(t, err)
	require.Len(t, requests.GatewayRequests, 2)
	require.NotEmpty(t, requests.NextPageToken)
	for _, r := range requests.GatewayRequests {
		require.Contains(t, r.RequestHeaders, "Authorization: [redacted]")
	}
}
