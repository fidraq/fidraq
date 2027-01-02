package mpgs_test

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs/mpgstest"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	adapter "github.com/fidraq/fidraq/khazina/internal/payments/mpgs"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
)

const returnURL = "https://return.fidraq.test/back"

type action string

const (
	prepare      action = "prepare"
	inspect      action = "inspect"
	start        action = "start"
	resume       action = "continue"
	lost         action = "continue_after_a_lost_answer"
	answerFirst  action = "challenge_from_the_first_answer"
	answer       action = "challenge"
	capture      action = "capture"
	status       action = "status"
	capabilities action = "capabilities"
)

type outcome struct {
	step    gateway.Step
	config  gateway.ClientConfig
	details gateway.PaymentMethodDetails
	caps    gateway.Capabilities
	err     error
}

type call struct {
	do     action
	result mpgstest.ChallengeResult
	vsFake bool
	want   func(t *testing.T, o outcome)
}

type scenario struct {
	name          string
	card          string
	expiry        mpgstest.Expiry
	payerIP       string
	wrongPassword bool
	noCode        bool
	calls         []call
}

func wantStatus(s gateway.Status) func(*testing.T, outcome) {
	return func(t *testing.T, o outcome) {
		t.Helper()
		require.NoError(t, o.err)
		require.NoError(t, o.step.Validate())
		require.Equal(t, s, o.step.Status)
	}
}

func wantFailure(code gateway.FailureCode, gatewayCode string) func(*testing.T, outcome) {
	return func(t *testing.T, o outcome) {
		t.Helper()
		wantStatus(gateway.StatusFailed)(t, o)
		require.Equal(t, code, o.step.Failure.Code)
		require.Equal(t, gatewayCode, o.step.Failure.GatewayCode)
	}
}

func wantChallengeFailure(code gateway.FailureCode, gatewayCode string, status gateway.AuthenticationStatus) func(*testing.T, outcome) {
	return func(t *testing.T, o outcome) {
		t.Helper()
		wantFailure(code, gatewayCode)(t, o)
		require.Equal(t, gateway.AuthenticationThreeDSecure, o.step.Authentication.Method)
		require.Equal(t, status, *o.step.Authentication.Status)
	}
}

func wantStillPending(t *testing.T, o outcome) {
	t.Helper()
	wantChallenge(t, o)
	require.Equal(t, "AUTHENTICATION_PENDING", o.step.PendingCode)
	require.Equal(t, gateway.AuthenticationThreeDSecure, o.step.Authentication.Method)
	require.Nil(t, o.step.Authentication.Status)
}

func wantAuthenticated(t *testing.T, o outcome) {
	t.Helper()
	wantStatus(gateway.StatusCapturing)(t, o)
	require.Equal(t, gateway.AuthenticationThreeDSecure, o.step.Authentication.Method)
	require.Equal(t, gateway.AuthenticationAuthenticated, *o.step.Authentication.Status)
	require.NotNil(t, o.step.Authentication.ECI)
	require.Nil(t, o.step.Authentication.LiabilityShift)
	require.NotNil(t, o.step.GatewayData)
}

func wantChallenge(t *testing.T, o outcome) {
	t.Helper()
	wantStatus(gateway.StatusRequiresAction)(t, o)
	require.Equal(t, "form_post", o.step.NextAction.Kind())
	require.True(t, strings.HasPrefix(o.step.NextAction.FormPost.URL, "https://"))
	require.NotEmpty(t, o.step.NextAction.FormPost.Fields["creq"])
}

func wantDeviceCheck(t *testing.T, o outcome) {
	t.Helper()
	wantStatus(gateway.StatusRequiresAction)(t, o)
	require.Equal(t, "device_check", o.step.NextAction.Kind())
	require.True(t, strings.HasPrefix(o.step.NextAction.DeviceCheck.URL, "https://"))
	require.NotEmpty(t, o.step.NextAction.DeviceCheck.Fields["threeDSMethodData"])
	require.Equal(t, gateway.MaxDeviceCheckWait, o.step.NextAction.DeviceCheck.WaitLimit)
	require.NotNil(t, o.step.PaymentMethodDetails)
}

func wantSession(t *testing.T, o outcome) {
	t.Helper()
	require.NoError(t, o.err)
	form, ok := o.config.Card.(gateway.MPGSHostedSession)
	require.True(t, ok, "MPGS prepares a hosted session, got %T", o.config.Card)
	require.True(t, strings.HasPrefix(form.ScriptURL, "https://"))
	require.Contains(t, form.ScriptURL, "/form/version/100/merchant/")
	require.True(t, strings.HasSuffix(form.ScriptURL, "/session.js"))
	require.True(t, strings.HasPrefix(form.SessionID, "SESSION"))
}

func wantCard(brand, localBrand, last4 string) func(*testing.T, outcome) {
	return func(t *testing.T, o outcome) {
		t.Helper()
		require.NoError(t, o.err)
		require.Equal(t, &gateway.CardDetails{Brand: brand, LocalBrand: localBrand, Last4: last4, ExpMonth: 1, ExpYear: 2039, Funding: "debit"}, o.details.Card)
	}
}

func wantErr(target error) func(*testing.T, outcome) {
	return func(t *testing.T, o outcome) {
		t.Helper()
		require.ErrorIs(t, o.err, target)
	}
}

func challengeEnds(name string, result mpgstest.ChallengeResult, vsFake bool, want func(*testing.T, outcome)) scenario {
	return scenario{name: name, card: mpgstest.ChallengeCard, expiry: mpgstest.Approved, calls: []call{
		{do: prepare, want: wantSession},
		{do: start, want: wantDeviceCheck, vsFake: vsFake},
		{do: resume, want: wantChallenge, vsFake: vsFake},
		{do: answer, result: result},
		{do: resume, want: want, vsFake: vsFake},
	}}
}

func payFailure(name string, expiry mpgstest.Expiry, code gateway.FailureCode, gatewayCode string) scenario {
	read := wantFailure(code, gatewayCode)
	if gatewayCode == "UNKNOWN" {
		read = wantErr(gateway.ErrOutcomeUnclear)
	}
	return scenario{name: name, card: mpgstest.FrictionlessCard, expiry: expiry, calls: []call{
		{do: prepare, want: wantSession},
		{do: start, want: wantDeviceCheck, vsFake: true},
		{do: resume, want: wantAuthenticated, vsFake: true},
		{do: capture, want: wantFailure(code, gatewayCode), vsFake: true},
		{do: status, want: read},
	}}
}

var scenarios = []scenario{
	{name: "frictionless_approved", card: mpgstest.FrictionlessCard, expiry: mpgstest.Approved, calls: []call{
		{do: prepare, want: wantSession},
		{do: inspect, want: wantCard("mastercard", "", "2346")},
		{do: start, want: wantDeviceCheck, vsFake: true},
		{do: resume, want: wantAuthenticated, vsFake: true},
		{do: capture, want: wantStatus(gateway.StatusSucceeded), vsFake: true},
		{do: status, want: wantStatus(gateway.StatusSucceeded)},
	}},
	{name: "challenge_authenticated", card: mpgstest.ChallengeCard, expiry: mpgstest.Approved, calls: []call{
		{do: prepare, want: wantSession},
		{do: start, want: wantDeviceCheck, vsFake: true},
		{do: resume, want: wantChallenge, vsFake: true},
		{do: resume, want: wantChallenge},
		{do: answer, result: mpgstest.Authenticated},
		{do: resume, want: wantAuthenticated, vsFake: true},
		{do: capture, want: wantStatus(gateway.StatusSucceeded), vsFake: true},
	}},
	{name: "payer_answer_lost", card: mpgstest.ChallengeCard, expiry: mpgstest.Approved, calls: []call{
		{do: prepare, want: wantSession},
		{do: start, want: wantDeviceCheck},
		{do: resume, want: wantChallenge},
		{do: lost, want: wantChallenge},
		{do: answer, result: mpgstest.Authenticated},
		{do: resume, want: wantAuthenticated},
		{do: capture, want: wantStatus(gateway.StatusSucceeded)},
	}},
	{name: "payer_answer_lost_first_challenge", card: mpgstest.ChallengeCard, expiry: mpgstest.Approved, calls: []call{
		{do: prepare, want: wantSession},
		{do: start, want: wantDeviceCheck},
		{do: resume, want: wantChallenge},
		{do: lost, want: wantChallenge},
		{do: answerFirst, result: mpgstest.Authenticated},
		{do: resume, want: wantAuthenticated},
		{do: capture, want: wantStatus(gateway.StatusSucceeded)},
	}},
	{name: "challenge_unauthenticated", card: mpgstest.ChallengeCard, expiry: mpgstest.Approved, calls: []call{
		{do: prepare, want: wantSession},
		{do: start, want: wantDeviceCheck, vsFake: true},
		{do: resume, want: wantChallenge, vsFake: true},
		{do: answer, result: mpgstest.Unauthenticated},
		{do: resume, want: wantChallengeFailure(gateway.FailureAuthenticationFailed, "AUTHENTICATION_FAILED", gateway.AuthenticationFailed), vsFake: true},
	}},
	{name: "challenge_cancelled", card: mpgstest.ChallengeCard, expiry: mpgstest.Approved, calls: []call{
		{do: prepare, want: wantSession},
		{do: start, want: wantDeviceCheck, vsFake: true},
		{do: resume, want: wantChallenge, vsFake: true},
		{do: answer, result: mpgstest.Cancelled},
		{do: resume, want: wantChallengeFailure(gateway.FailureAuthenticationFailed, "AUTHENTICATION_FAILED", gateway.AuthenticationFailed), vsFake: true},
	}},
	challengeEnds("challenge_not_available", mpgstest.NotAvailable, false, wantChallengeFailure(gateway.FailureAuthenticationUnavailable, "AUTHENTICATION_UNAVAILABLE", gateway.AuthenticationUnavailable)),
	challengeEnds("challenge_rejected", mpgstest.Rejected, false, wantChallengeFailure(gateway.FailureAuthenticationFailed, "AUTHENTICATION_REJECTED", gateway.AuthenticationFailed)),
	challengeEnds("challenge_server_error", mpgstest.ServerError, true, wantStillPending),
	challengeEnds("challenge_policy_error", mpgstest.PolicyError, true, wantStillPending),
	payFailure("pay_declined", mpgstest.Declined, gateway.FailureCardDeclined, "DECLINED"),
	payFailure("pay_expired_card", mpgstest.ExpiredCard, gateway.FailureExpiredCard, "EXPIRED_CARD"),
	payFailure("pay_timed_out", mpgstest.TimedOut, gateway.FailureProcessingError, "TIMED_OUT"),
	payFailure("pay_acquirer_system_error", mpgstest.AcquirerSystemError, gateway.FailureProcessingError, "ACQUIRER_SYSTEM_ERROR"),
	payFailure("pay_unspecified_failure", mpgstest.UnspecifiedFailure, gateway.FailureProcessingError, "UNSPECIFIED_FAILURE"),
	payFailure("pay_unknown", mpgstest.Unknown, gateway.FailureProcessingError, "UNKNOWN"),
	{name: "pay_from_private_ip", card: mpgstest.FrictionlessCard, expiry: mpgstest.Approved, payerIP: "127.0.0.1", calls: []call{
		{do: prepare, want: wantSession},
		{do: start, want: wantDeviceCheck},
		{do: resume, want: wantAuthenticated},
		{do: capture, want: wantStatus(gateway.StatusSucceeded)},
	}},
	{name: "pay_without_security_code", card: mpgstest.FrictionlessCard, expiry: mpgstest.Approved, noCode: true, calls: []call{
		{do: prepare, want: wantSession},
		{do: inspect, want: wantErr(gateway.ErrInvalidToken)},
		{do: start, want: wantDeviceCheck},
		{do: resume, want: wantAuthenticated},
		{do: capture, want: wantFailure(gateway.FailureProcessingError, "INVALID_REQUEST")},
		{do: status, want: wantErr(gateway.ErrTransactionNotFound)},
	}},
	{name: "capture_not_found", card: mpgstest.FrictionlessCard, expiry: mpgstest.Approved, calls: []call{
		{do: prepare, want: wantSession},
		{do: start, want: wantDeviceCheck, vsFake: true},
		{do: resume, want: wantAuthenticated, vsFake: true},
		{do: status, want: wantErr(gateway.ErrTransactionNotFound), vsFake: true},
	}},
	{name: "mada_mastercard", card: mpgstest.MadaMastercard, expiry: mpgstest.Approved, calls: []call{
		{do: prepare, want: wantSession},
		{do: inspect, want: wantCard("mastercard", "mada", "9146")},
		{do: start, want: wantFailure(gateway.FailureAuthenticationUnavailable, "AUTHENTICATION_NOT_SUPPORTED")},
	}},
	{name: "capabilities", calls: []call{
		{do: capabilities, vsFake: true, want: func(t *testing.T, o outcome) {
			require.NoError(t, o.err)
			require.Contains(t, o.caps.CardBrands, gateway.BrandMastercard)
			require.Contains(t, o.caps.Currencies, "BHD")
		}},
	}},
	{name: "wrong_password", wrongPassword: true, calls: []call{
		{do: capabilities, want: wantErr(gateway.ErrInvalidCredentials), vsFake: true},
	}},
}

type runner struct {
	t       *testing.T
	ctx     context.Context
	a       *adapter.Adapter
	attempt gateway.Attempt
	session string
	last    gateway.Step
	fill    func(session string) error
	solve   func(step gateway.Step, result mpgstest.ChallengeResult) error
	look    func(check *gateway.DeviceCheck) error
	looked  bool
	before  json.RawMessage
	first   gateway.Step
}

func newAttempt(id uuid.UUID, payerIP string) gateway.Attempt {
	at := gateway.Attempt{
		ID:             id,
		IntentID:       uuid.New(),
		AmountMinor:    money.MinorAmount(1000),
		Currency:       money.Currency("BHD"),
		Reference:      "order-1001",
		Payer:          gateway.Payer{Name: "Saleh Al-Rundi", Email: "abualbaqa.alrundi@example.com", Phone: "+966501234567"},
		PayerUserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
	}
	at.PayerIP = netip.MustParseAddr(mpgstest.PublicIP)
	if payerIP != "" {
		at.PayerIP = netip.MustParseAddr(payerIP)
	}
	return at
}

func (r *runner) run(c call) outcome {
	r.t.Helper()
	intent := gateway.Intent{ID: r.attempt.IntentID, AmountMinor: r.attempt.AmountMinor, Currency: r.attempt.Currency}
	var o outcome
	switch c.do {
	case prepare:
		o.config, o.err = r.a.Prepare(r.ctx, intent, gateway.MethodCard)
		if o.err == nil {
			r.session = o.config.Card.(gateway.MPGSHostedSession).SessionID
			require.NoError(r.t, r.fill(r.session))
		}
	case inspect:
		o.details, o.err = r.a.Inspect(r.ctx, intent, r.session)
	case start:
		o.step, o.err = r.a.Start(r.ctx, r.attempt, gateway.StartInput{
			Token:     r.session,
			ReturnURL: returnURL,
			Browser:   gateway.Browser{AcceptHeader: "text/html", Language: "en-US", ScreenWidth: 1920, ScreenHeight: 1080, ColorDepth: 24, TimeZoneOffset: -180},
		})
	case answerFirst:
		require.NoError(r.t, r.solve(r.first, c.result))
		return o
	case lost:
		r.first = r.last
		r.attempt.GatewayData = r.before
		o.step, o.err = r.a.Continue(r.ctx, r.attempt)
	case resume:
		r.before = r.attempt.GatewayData
		if check := r.last.NextAction; check != nil && check.DeviceCheck != nil && r.look != nil {
			require.NoError(r.t, r.look(check.DeviceCheck))
			r.looked = true
		}
		o.step, o.err = r.a.Continue(r.ctx, r.attempt)
	case answer:
		require.NoError(r.t, r.solve(r.last, c.result))
		return o
	case capture:
		o.step, o.err = r.a.Capture(r.ctx, r.attempt)
	case status:
		o.step, o.err = r.a.Status(r.ctx, r.attempt)
	case capabilities:
		o.caps, o.err = r.a.Capabilities(r.ctx)
	}
	if o.err == nil && o.step.GatewayData != nil {
		r.attempt.GatewayData = o.step.GatewayData
	}
	if o.step.Status != "" {
		r.last = o.step
	}
	return o
}

func gatewayData(t *testing.T, step gateway.Step) map[string]any {
	t.Helper()
	var d map[string]any
	require.NoError(t, json.Unmarshal(step.GatewayData, &d))
	return d
}
