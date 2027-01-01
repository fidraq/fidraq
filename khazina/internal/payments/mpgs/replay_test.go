package mpgs_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	mpgsclient "github.com/fidraq/fidraq/khazina/internal/clients/mpgs"
	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs/mpgstest"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	adapter "github.com/fidraq/fidraq/khazina/internal/payments/mpgs"
)

type recordedAnswer struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

var merchantPrefix = regexp.MustCompile(`^/api/rest/version/[0-9]+/merchant/[^/]+/`)

func merchantPath(p string) string {
	return merchantPrefix.ReplaceAllString(p, "")
}

type fixture struct {
	AttemptID uuid.UUID        `json:"attempt_id"`
	Answers   []recordedAnswer `json:"answers"`
}

type sentRequest struct {
	method string
	path   string
	body   map[string]any
}

type replay struct {
	mu      sync.Mutex
	answers []recordedAnswer
	sent    []sentRequest
}

func loadFixture(t *testing.T, name string) fixture {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	require.NoError(t, err, "run mise run test:mpgs -- -record to record the fixtures")
	var f fixture
	require.NoError(t, json.Unmarshal(raw, &f))
	return f
}

func replayed(t *testing.T, f fixture) (*adapter.Adapter, *replay) {
	t.Helper()
	rp := &replay{answers: f.Answers}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rp.mu.Lock()
		defer rp.mu.Unlock()
		sent := sentRequest{method: r.Method, path: r.URL.Path}
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			if err := json.Unmarshal(b, &sent.body); err != nil {
				t.Errorf("the adapter sent a body that is not JSON: %v", err)
				rw.WriteHeader(http.StatusTeapot)
				return
			}
		}
		rp.sent = append(rp.sent, sent)
		if len(rp.answers) == 0 {
			t.Errorf("the adapter made a call the recording does not have: %s %s", r.Method, r.URL.Path)
			rw.WriteHeader(http.StatusTeapot)
			return
		}
		next := rp.answers[0]
		rp.answers = rp.answers[1:]
		if r.Method != next.Method || merchantPath(r.URL.Path) != next.Path {
			t.Errorf("the adapter asked %s %s where the recording answered %s %s", r.Method, merchantPath(r.URL.Path), next.Method, next.Path)
			rw.WriteHeader(http.StatusTeapot)
			return
		}
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(next.Status)
		_, _ = rw.Write(next.Body)
	}))
	t.Cleanup(srv.Close)
	client, err := mpgsclient.New(mpgsclient.Config{Host: strings.TrimPrefix(srv.URL, "https://"), MerchantID: "TESTMERCHANT", Password: "pw"}, srv.Client())
	require.NoError(t, err)
	return adapter.New(client, ""), rp
}

func replayScenario(t *testing.T, sc scenario) ([]outcome, *replay) {
	t.Helper()
	f := loadFixture(t, sc.name)
	a, rp := replayed(t, f)
	r := &runner{
		t:       t,
		ctx:     context.Background(),
		a:       a,
		attempt: newAttempt(f.AttemptID, sc.payerIP),
		fill:    func(string) error { return nil },
		solve:   func(gateway.Step, mpgstest.ChallengeResult) error { return nil },
	}
	outcomes := make([]outcome, len(sc.calls))
	for i, c := range sc.calls {
		outcomes[i] = r.run(c)
		if c.want != nil {
			c.want(t, outcomes[i])
		}
	}
	require.Empty(t, rp.answers, "the recording has answers the adapter never asked for")
	return outcomes, rp
}

func scenarioNamed(t *testing.T, name string) scenario {
	t.Helper()
	for _, sc := range scenarios {
		if sc.name == name {
			return sc
		}
	}
	t.Fatalf("no scenario %s", name)
	return scenario{}
}

func TestRecordedScenarios(t *testing.T) {
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			replayScenario(t, sc)
		})
	}
}

func TestRequestsCarryWhatMPGSNeeds(t *testing.T) {
	_, rp := replayScenario(t, scenarioNamed(t, "frictionless_approved"))
	require.Len(t, rp.sent, 6)
	require.Equal(t, http.MethodGet, rp.sent[5].method)

	initiate := rp.sent[2]
	require.Equal(t, http.MethodPut, initiate.method)
	require.True(t, strings.HasSuffix(initiate.path, "/transaction/auth"))
	require.Equal(t, "INITIATE_AUTHENTICATION", initiate.body["apiOperation"])

	payer := rp.sent[3].body
	require.Equal(t, "AUTHENTICATE_PAYER", payer["apiOperation"])
	require.Equal(t, returnURL, payer["authentication"].(map[string]any)["redirectResponseUrl"])
	require.Equal(t, mpgstest.PublicIP, payer["device"].(map[string]any)["ipAddress"])
	require.Equal(t, "1.000", payer["order"].(map[string]any)["amount"])
	browser := payer["device"].(map[string]any)["browserDetails"].(map[string]any)
	require.EqualValues(t, 1920, browser["screenWidth"], "the browser details from the start survive the device check")
	require.Equal(t, "en-US", browser["language"])
	require.Equal(t, "text/html", browser["acceptHeaders"])

	pay := rp.sent[4]
	require.True(t, strings.HasSuffix(pay.path, "/transaction/capture"))
	require.Equal(t, "PAY", pay.body["apiOperation"])
	require.Equal(t, "auth", pay.body["authentication"].(map[string]any)["transactionId"])
	require.Equal(t, mpgstest.PublicIP, pay.body["device"].(map[string]any)["ipAddress"])
	order := pay.body["order"].(map[string]any)
	require.Equal(t, "1.000", order["amount"])
	require.Equal(t, "BHD", order["currency"])
	require.Equal(t, false, order["acceptPartialAmount"])
	require.Equal(t, "order-1001", order["reference"])
	require.Equal(t, payer["session"], pay.body["session"])
}

func TestAPrivatePayerAddressIsNeverSent(t *testing.T) {
	_, rp := replayScenario(t, scenarioNamed(t, "pay_from_private_ip"))
	sent := 0
	for _, r := range rp.sent {
		if device, ok := r.body["device"].(map[string]any); ok {
			require.NotContains(t, device, "ipAddress", "%s %s", r.method, r.path)
			sent++
		}
	}
	require.Equal(t, 1, sent, "Authenticate Payer still describes the browser; Pay leaves the device out when it has no address")
}

func TestTheBankHearsWhoIsPaying(t *testing.T) {
	_, rp := replayScenario(t, scenarioNamed(t, "frictionless_approved"))
	for _, r := range rp.sent {
		if r.body["apiOperation"] != "AUTHENTICATE_PAYER" {
			continue
		}
		require.Equal(t, map[string]any{"email": "abualbaqa.alrundi@example.com", "mobilePhone": "+966501234567"}, r.body["customer"])
		require.Equal(t, map[string]any{"provided": map[string]any{"card": map[string]any{"nameOnCard": "Saleh Al-Rundi"}}}, r.body["sourceOfFunds"])
		return
	}
	t.Fatal("no Authenticate Payer was sent")
}

func TestChallengeIsKeptForALaterContinue(t *testing.T) {
	outcomes, _ := replayScenario(t, scenarioNamed(t, "challenge_authenticated"))

	first, again := outcomes[2].step, outcomes[3].step
	require.Equal(t, first.NextAction, again.NextAction)
	d := gatewayData(t, again)
	require.NotContains(t, d, "payer", "the device check is over once the payer is authenticated")
	require.EqualValues(t, 1, d["v"])
	require.NotEmpty(t, d["session"])
	require.NotEmpty(t, d["challenge"])
}

func TestRecordingsKeepNoSecrets(t *testing.T) {
	entries, err := os.ReadDir("testdata")
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join("testdata", e.Name()))
		require.NoError(t, err)
		keys := regexp.MustCompile(`"aes256Key":\s*"([^"]*)"`).FindAllStringSubmatch(string(raw), -1)
		require.Equal(t, strings.Count(string(raw), "aes256Key"), len(keys), e.Name())
		for _, k := range keys {
			require.Equal(t, "[redacted]", k[1], e.Name())
		}
		if mid := os.Getenv("KHAZINA_TEST_MPGS_MERCHANT_ID"); mid != "" {
			require.NotContains(t, string(raw), mid, e.Name())
		}
	}
}

func TestARefusedPayerCallEndsTheAttemptSoTheCustomerCanTryAgain(t *testing.T) {
	f := loadFixture(t, "challenge_authenticated")
	refused := recordedAnswer{Method: http.MethodPut, Path: f.Answers[2].Path, Status: http.StatusBadRequest, Body: json.RawMessage(`{"result":"ERROR","error":{"cause":"INVALID_REQUEST","explanation":"Value is invalid"}}`)}
	a, rp := replayed(t, fixture{AttemptID: f.AttemptID, Answers: []recordedAnswer{f.Answers[1], refused}})
	at := newAttempt(f.AttemptID, "")
	started, err := a.Start(context.Background(), at, gateway.StartInput{Token: "SESSION0000000000000000000000001", ReturnURL: returnURL})
	require.NoError(t, err)
	at.GatewayData = started.GatewayData

	step, err := a.Continue(context.Background(), at)

	require.NoError(t, err)
	require.Equal(t, gateway.StatusFailed, step.Status)
	require.Equal(t, gateway.FailureProcessingError, step.Failure.Code)
	require.Nil(t, step.NextAction)
	require.NotContains(t, gatewayData(t, step), "payer", "a refused call is not sent again")
	require.Empty(t, rp.answers)
}

func TestABusyGatewayLeavesTheAttemptOpenToTryAgain(t *testing.T) {
	f := loadFixture(t, "challenge_authenticated")
	busy := recordedAnswer{Method: http.MethodPut, Path: f.Answers[2].Path, Status: http.StatusInternalServerError, Body: json.RawMessage(`{"result":"ERROR","error":{"cause":"SERVER_BUSY"}}`)}
	a, rp := replayed(t, fixture{AttemptID: f.AttemptID, Answers: []recordedAnswer{f.Answers[1], busy}})
	at := newAttempt(f.AttemptID, "")
	started, err := a.Start(context.Background(), at, gateway.StartInput{Token: "SESSION0000000000000000000000001", ReturnURL: returnURL})
	require.NoError(t, err)
	at.GatewayData = started.GatewayData

	step, err := a.Continue(context.Background(), at)

	require.Error(t, err, "a busy gateway is not a verdict on the payment")
	require.Empty(t, step.Status)
	require.Empty(t, rp.answers)
}

func TestAPayerAnswerThatWasLostIsAskedForAgain(t *testing.T) {
	outcomes, _ := replayScenario(t, scenarioNamed(t, "payer_answer_lost"))
	require.Equal(t, "form_post", outcomes[3].step.NextAction.Kind(), "the gateway hands out a fresh challenge for the same payment")
}
