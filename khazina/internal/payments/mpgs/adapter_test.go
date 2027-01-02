package mpgs

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
)

type answering struct {
	status int
	body   string
	sent   map[string]any
	calls  int
	notify string
}

func adapterAnswering(t *testing.T, status int, body string) (*Adapter, *answering) {
	t.Helper()
	return adapterNotifying(t, status, body, "")
}

func adapterNotifying(t *testing.T, status int, body, notify string) (*Adapter, *answering) {
	t.Helper()
	a := &answering{status: status, body: body, notify: notify}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		a.calls++
		a.sent = nil
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			if err := json.Unmarshal(b, &a.sent); err != nil {
				t.Errorf("the adapter sent a body that is not JSON: %v", err)
			}
		}
		rw.WriteHeader(a.status)
		_, _ = rw.Write([]byte(a.body))
	}))
	t.Cleanup(srv.Close)
	client, err := mpgs.New(mpgs.Config{Host: strings.TrimPrefix(srv.URL, "https://"), MerchantID: "TESTMERCHANT", Password: "pw"}, srv.Client())
	require.NoError(t, err)
	return New(client, a.notify), a
}

func TestInspectRefusesTokensThatHoldNoCard(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		token  string
	}{
		"malformed": {http.StatusBadRequest, `{"result":"ERROR","error":{"cause":"INVALID_REQUEST","explanation":"Value is invalid","field":"sessionId"}}`, "SESSION1"},
		"empty":     {http.StatusOK, `{"session":{"id":"SESSION1","updateStatus":"NO_UPDATE"}}`, "SESSION1"},
		"no token":  {http.StatusOK, `{}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := adapterAnswering(t, tc.status, tc.body)
			_, err := a.Inspect(context.Background(), gateway.Intent{}, tc.token)
			require.ErrorIs(t, err, gateway.ErrInvalidToken)
		})
	}
}

func TestInspectPassesGatewayTroubleThrough(t *testing.T) {
	a, _ := adapterAnswering(t, http.StatusInternalServerError, `{"result":"ERROR","error":{"cause":"SERVER_BUSY"}}`)
	_, err := a.Inspect(context.Background(), gateway.Intent{}, "SESSION1")
	require.Error(t, err)
	require.NotErrorIs(t, err, gateway.ErrInvalidToken)
}

func TestStatusOnlyTrustsNotFoundForThisCapture(t *testing.T) {
	for name, explanation := range map[string]string{
		"other order":       "Unable to find order 11111111-1111-1111-1111-111111111111 and transaction capture for merchant TESTMERCHANT",
		"other transaction": "Unable to find order " + payment.ID.String() + " and transaction auth for merchant TESTMERCHANT",
		"malformed request": "Value '' is invalid",
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := adapterAnswering(t, http.StatusBadRequest, `{"result":"ERROR","error":{"cause":"INVALID_REQUEST","explanation":"`+explanation+`"}}`)
			ctx, logs := logged()
			_, err := a.Status(ctx, payment)
			require.Error(t, err)
			require.NotErrorIs(t, err, gateway.ErrTransactionNotFound)
			require.Contains(t, logs.String(), `"alert":"gateway_unexpected"`)
		})
	}

	a, _ := adapterAnswering(t, http.StatusBadRequest, `{"result":"ERROR","error":{"cause":"INVALID_REQUEST","explanation":"Unable to find order `+payment.ID.String()+` and transaction capture for merchant TESTMERCHANT"}}`)
	_, err := a.Status(context.Background(), payment)
	require.ErrorIs(t, err, gateway.ErrTransactionNotFound)
}

func TestAReadOfUnknownSaysNothingAboutTheCapture(t *testing.T) {
	for code, unclear := range map[string]bool{"UNKNOWN": true, "DECLINED": false, "TIMED_OUT": false} {
		t.Run(code, func(t *testing.T) {
			body, err := json.Marshal(captureAnswer(payment, "FAILURE", code, "0.000"))
			require.NoError(t, err)
			a, _ := adapterAnswering(t, http.StatusOK, string(body))

			step, err := a.Status(context.Background(), payment)

			if unclear {
				require.ErrorIs(t, err, gateway.ErrOutcomeUnclear)
				return
			}
			require.NoError(t, err)
			require.Equal(t, gateway.StatusFailed, step.Status)
		})
	}
}

func TestCaptureLeavesOutAReferenceMPGSWouldRefuse(t *testing.T) {
	at := payment
	at.GatewayData = json.RawMessage(`{"v":1,"session":"SESSION1"}`)
	a, got := adapterAnswering(t, http.StatusOK, `{"result":"PENDING"}`)

	at.Reference = strings.Repeat("r", 41)
	_, err := a.Capture(context.Background(), at)
	require.NoError(t, err)
	require.NotContains(t, got.sent["order"], "reference")

	at.Reference = strings.Repeat("r", 40)
	_, err = a.Capture(context.Background(), at)
	require.NoError(t, err)
	require.Equal(t, at.Reference, got.sent["order"].(map[string]any)["reference"])

	at.Reference = ""
	_, err = a.Capture(context.Background(), at)
	require.NoError(t, err)
	require.NotContains(t, got.sent["order"], "reference")
}

func TestCaptureWithoutAnIPLeavesTheFieldOut(t *testing.T) {
	at := payment
	at.GatewayData = json.RawMessage(`{"v":1,"session":"SESSION1"}`)
	a, got := adapterAnswering(t, http.StatusOK, `{"result":"PENDING"}`)

	_, err := a.Capture(context.Background(), at)

	require.NoError(t, err)
	require.NotContains(t, got.sent, "device")
}

func TestOnlyAPublicPayerIPReachesTheBank(t *testing.T) {
	cases := map[string]string{
		"8.8.8.8":              "8.8.8.8",
		"::ffff:8.8.8.8":       "8.8.8.8",
		"2001:4860:4860::8888": "2001:4860:4860::8888",
		"::1":                  "",
		"127.0.0.1":            "",
		"10.0.0.7":             "",
		"192.168.1.20":         "",
		"100.64.1.1":           "",
		"198.18.0.1":           "",
		"203.0.113.9":          "",
		"2001:db8::1":          "",
		"fd00::1":              "",
		"fe80::1":              "",
	}
	for from, want := range cases {
		t.Run(from, func(t *testing.T) {
			at := payment
			at.PayerIP = netip.MustParseAddr(from)
			at.GatewayData = json.RawMessage(`{"v":1,"session":"SESSION1"}`)
			a, got := adapterAnswering(t, http.StatusOK, `{"result":"PENDING"}`)

			_, err := a.Capture(context.Background(), at)

			require.NoError(t, err)
			if want == "" {
				require.NotContains(t, got.sent, "device")
				return
			}
			require.Equal(t, map[string]any{"ipAddress": want}, got.sent["device"])
		})
	}
}

func TestCaptureNeedsItsGatewayData(t *testing.T) {
	a, got := adapterAnswering(t, http.StatusOK, `{}`)
	_, err := a.Capture(context.Background(), payment)
	require.Error(t, err)
	require.Zero(t, got.calls)
}

func TestCapabilities(t *testing.T) {
	a, _ := adapterAnswering(t, http.StatusUnauthorized, `{"result":"ERROR","error":{"cause":"INVALID_REQUEST","explanation":"Invalid credentials."}}`)
	_, err := a.Capabilities(context.Background())
	require.ErrorIs(t, err, gateway.ErrInvalidCredentials)

	a, _ = adapterAnswering(t, http.StatusBadRequest, `{"result":"ERROR","error":{"cause":"INVALID_REQUEST","explanation":"Request does not match any supported operation"}}`)
	_, err = a.Capabilities(context.Background())
	require.Error(t, err)
	require.NotErrorIs(t, err, gateway.ErrInvalidCredentials)

	a, _ = adapterAnswering(t, http.StatusCreated, `{"result":"SUCCESS","paymentTypes":{}}`)
	caps, err := a.Capabilities(context.Background())
	require.NoError(t, err)
	require.Equal(t, gateway.Capabilities{CardBrands: []gateway.CardBrand{}, Currencies: []string{}}, caps)
}

func TestCardTypesBecomeTheSameBrandsWhateverTheGatewayCallsThem(t *testing.T) {
	a, _ := adapterAnswering(t, http.StatusOK, `{"result":"SUCCESS","paymentTypes":{"card":{"cardTypes":[
		{"cardType":"VISA"},{"cardType":"MasterCard"},{"cardType":"American Express"},{"cardType":"AMEX"},
		{"cardType":"DINERS_CLUB"},{"cardType":"CHINA_UNIONPAY"},{"cardType":"JCB"},{"cardType":"Some New Card"}
	],"currencies":[{"currency":"BHD"}]}}}`)

	caps, err := a.Capabilities(context.Background())

	require.NoError(t, err)
	require.Equal(t, []gateway.CardBrand{
		gateway.BrandVisa, gateway.BrandMastercard, gateway.BrandAmex,
		gateway.BrandDinersClub, gateway.BrandUnionPay, gateway.BrandJCB, "some new card",
	}, caps.CardBrands)
}

func TestPrepareOnlyOffersCards(t *testing.T) {
	a, got := adapterAnswering(t, http.StatusCreated, `{"session":{"id":"SESSION1"}}`)
	_, err := a.Prepare(context.Background(), gateway.Intent{}, gateway.MethodType("bank_transfer"))
	require.Error(t, err)
	require.Zero(t, got.calls)

	a, _ = adapterAnswering(t, http.StatusCreated, `{"session":{}}`)
	_, err = a.Prepare(context.Background(), gateway.Intent{}, gateway.MethodCard)
	require.Error(t, err)
}

func TestThePaymentAsksForNotificationsOnlyWhenTheyCanBeChecked(t *testing.T) {
	at := payment
	at.GatewayData = json.RawMessage(`{"v":1,"session":"SESSION1"}`)
	quiet, got := adapterAnswering(t, http.StatusOK, `{"result":"PENDING"}`)
	_, err := quiet.Capture(context.Background(), at)
	require.NoError(t, err)
	require.NotContains(t, got.sent["order"], "notificationUrl", "without a saved secret MPGS is told nothing")

	url := "https://api.fidraq.test/v1/gateways/gw_1/notifications"
	told, got := adapterNotifying(t, http.StatusOK, `{"result":"PENDING"}`, url)
	_, err = told.Capture(context.Background(), at)
	require.NoError(t, err)
	require.Equal(t, url, got.sent["order"].(map[string]any)["notificationUrl"])
}

func TestANotificationCountsOnlyWithTheExactSecret(t *testing.T) {
	secret := strings.Repeat("s", NotificationSecret)
	body := []byte(`{"order":{"id":"0b4a8a1e-6a65-4c34-9a3f-2f8b6b1c9d10"}}`)
	with := func(sent string) func(string) string {
		return func(name string) string {
			if http.CanonicalHeaderKey(name) == SecretHeader {
				return sent
			}
			return ""
		}
	}
	for _, sent := range []string{"", secret[:31], secret + "x", strings.ToUpper(secret)} {
		_, err := ReadNotification(with(sent), body, secret)
		require.ErrorIs(t, err, gateway.ErrNotificationRefused, sent)
	}
	_, err := ReadNotification(with(""), body, "")
	require.ErrorIs(t, err, gateway.ErrNotificationRefused, "no saved secret refuses everything, even an empty header")

	n, err := ReadNotification(with(secret), body, secret)
	require.NoError(t, err)
	require.True(t, n.Ours)
	require.Equal(t, "0b4a8a1e-6a65-4c34-9a3f-2f8b6b1c9d10", n.AttemptID.String())

	n, err = ReadNotification(with(secret), []byte(`{"order":{"id":"order-from-another-system"}}`), secret)
	require.NoError(t, err)
	require.False(t, n.Ours, "an order id that is not ours is accepted and ignored, so MPGS stops sending it")

	n, err = ReadNotification(with(secret), []byte(`not json`), secret)
	require.NoError(t, err, "a body we cannot read but signed with the secret is answered OK, so MPGS does not retry it twenty times")
	require.False(t, n.Ours)

	n, err = ReadNotification(with("wrong"), body, secret)
	require.ErrorIs(t, err, gateway.ErrNotificationRefused)
	require.True(t, n.Ours, "a refused notification still says which attempt it names, so only a real one marks the secret as wrong")
}

func TestAuthenticationAsksForNotificationsWhereMPGSAcceptsThem(t *testing.T) {
	url := "https://api.fidraq.test/v1/gateways/gw_1/notifications"
	a, got := adapterNotifying(t, http.StatusOK, `{"result":"FAILURE","response":{"gatewayRecommendation":"DO_NOT_PROCEED"}}`, url)
	_, _ = a.Start(context.Background(), payment, gateway.StartInput{Token: "SESSION1", ReturnURL: "https://checkout.fidraq.test/return"})
	require.Equal(t, 1, got.calls)
	require.Equal(t, url, got.sent["order"].(map[string]any)["notificationUrl"], "Initiate Authentication carries the address, so a challenge passed in the bank app is reported")

	a, got = adapterNotifying(t, http.StatusOK, `{"result":"SUCCESS","transaction":{"authenticationStatus":"AUTHENTICATION_AVAILABLE"},"response":{"gatewayRecommendation":"PROCEED"}}`, url)
	_, _ = a.Start(context.Background(), payment, gateway.StartInput{Token: "SESSION1", ReturnURL: "https://checkout.fidraq.test/return"})
	require.Equal(t, 2, got.calls)
	require.NotContains(t, got.sent["order"], "notificationUrl", "Authenticate Payer refuses the field")
}
