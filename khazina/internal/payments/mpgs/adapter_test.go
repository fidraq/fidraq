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
}

func adapterAnswering(t *testing.T, status int, body string) (*Adapter, *answering) {
	t.Helper()
	a := &answering{status: status, body: body}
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
	return New(client), a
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
	_, err := a.Prepare(context.Background(), gateway.Intent{}, gateway.MethodApplePay)
	require.Error(t, err)
	require.Zero(t, got.calls)

	a, _ = adapterAnswering(t, http.StatusCreated, `{"session":{}}`)
	_, err = a.Prepare(context.Background(), gateway.Intent{}, gateway.MethodCard)
	require.Error(t, err)
}
