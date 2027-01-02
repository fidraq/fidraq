package gatewaytest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
)

type Outcome int

const (
	Approve Outcome = iota
	Decline
	ChallengeThenApprove
	ChallengeFails
	ChallengeOpenOnceThenApprove
	ChallengeNeverAnswers
	PendingThenApprove
	PendingThenChallenge
	PendingTwiceThenApprove
	TimeoutAfterCharging
	NeverAnswers
	CrashBeforeSending
	NotFoundThenApprove
	TimeoutThenDeclined
)

const (
	InvalidToken = "fake_invalid_token"
	callTimeout  = 200 * time.Millisecond
)

var (
	ErrConnectionReset = errors.New("connection reset by peer after the request was sent")
	ErrOutOfOrder      = errors.New("fake gateway called out of order")
)

type attempt struct {
	outcome      Outcome
	chosen       bool
	started      bool
	starts       int
	challenged   bool
	pending      bool
	continues    int
	captures     int
	captureCalls int
	sent         []gateway.Attempt
	holds        map[string]*hold
	passed       bool
	charges      int
	statusCalls  int
	checking     bool
}

type hold struct {
	reached chan struct{}
	release chan struct{}
	once    sync.Once
}

type Fake struct {
	mu                 sync.Mutex
	attempts           map[uuid.UUID]*attempt
	byToken            map[string]Outcome
	inspectHolds       map[string]*hold
	refusesCredentials bool
	checksDevices      bool
	capabilityChecks   int
	prepares           int
}

func New() *Fake {
	return &Fake{attempts: map[uuid.UUID]*attempt{}, byToken: map[string]Outcome{}, inspectHolds: map[string]*hold{}}
}

func (f *Fake) RefuseCredentials() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refusesCredentials = true
}

func (f *Fake) CapabilityChecks() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.capabilityChecks
}

func (f *Fake) Capabilities(context.Context) (gateway.Capabilities, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.capabilityChecks++
	if f.refusesCredentials {
		return gateway.Capabilities{}, fmt.Errorf("%w: fake gateway", gateway.ErrInvalidCredentials)
	}
	return gateway.Capabilities{CardBrands: []gateway.CardBrand{gateway.BrandMastercard, gateway.BrandVisa}, Currencies: []string{"BHD"}}, nil
}

func (f *Fake) Will(attemptID uuid.UUID, o Outcome) {
	f.mu.Lock()
	defer f.mu.Unlock()
	at := f.get(attemptID)
	at.outcome = o
	at.chosen = true
}

func (f *Fake) WillForToken(token string, o Outcome) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byToken[token] = o
}

func (f *Fake) HoldStart(attemptID uuid.UUID) (reached <-chan struct{}, release func()) {
	return f.holdNext(attemptID, "start")
}

func (f *Fake) HoldCapture(attemptID uuid.UUID) (reached <-chan struct{}, release func()) {
	return f.holdNext(attemptID, "capture")
}

func (f *Fake) HoldInspect(token string) (reached <-chan struct{}, release func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inspectHolds[token] != nil {
		panic(fmt.Sprintf("fake gateway: inspect of token %q is already held", token))
	}
	h := &hold{reached: make(chan struct{}), release: make(chan struct{})}
	f.inspectHolds[token] = h
	return h.reached, func() { h.once.Do(func() { close(h.release) }) }
}

func (f *Fake) holdNext(attemptID uuid.UUID, call string) (<-chan struct{}, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	at := f.get(attemptID)
	if at.holds[call] != nil {
		panic(fmt.Sprintf("fake gateway: %s of attempt %s is already held", call, attemptID))
	}
	h := &hold{reached: make(chan struct{}), release: make(chan struct{})}
	at.holds[call] = h
	return h.reached, func() { h.once.Do(func() { close(h.release) }) }
}

func (f *Fake) wait(attemptID uuid.UUID, call string) {
	f.mu.Lock()
	at := f.get(attemptID)
	h := at.holds[call]
	delete(at.holds, call)
	f.mu.Unlock()
	if h != nil {
		close(h.reached)
		<-h.release
	}
}

func (f *Fake) Starts(attemptID uuid.UUID) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.get(attemptID).starts
}

func (f *Fake) Continues(attemptID uuid.UUID) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.get(attemptID).continues
}

func (f *Fake) Captures(attemptID uuid.UUID) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.get(attemptID).captureCalls
}

func (f *Fake) Sent(attemptID uuid.UUID) []gateway.Attempt {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.get(attemptID).sent)
}

func (f *Fake) Charges(attemptID uuid.UUID) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.get(attemptID).charges
}

func (f *Fake) Prepares() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.prepares
}

func (f *Fake) Prepare(_ context.Context, intent gateway.Intent, method gateway.MethodType) (gateway.ClientConfig, error) {
	f.mu.Lock()
	f.prepares++
	f.mu.Unlock()
	if method != gateway.MethodCard {
		return gateway.ClientConfig{}, fmt.Errorf("fake gateway does not offer %q", method)
	}
	return gateway.ClientConfig{Card: gateway.MPGSHostedSession{
		ScriptURL: "https://fake.gateway.test/hosted-fields.js",
		SessionID: "fake_session_" + intent.ID.String(),
	}}, nil
}

func (f *Fake) Inspect(_ context.Context, _ gateway.Intent, token string) (gateway.PaymentMethodDetails, error) {
	f.mu.Lock()
	h := f.inspectHolds[token]
	delete(f.inspectHolds, token)
	f.mu.Unlock()
	if h != nil {
		close(h.reached)
		<-h.release
	}
	if token == InvalidToken {
		return gateway.PaymentMethodDetails{}, gateway.ErrInvalidToken
	}
	return card(), nil
}

func (f *Fake) Start(_ context.Context, a gateway.Attempt, in gateway.StartInput) (gateway.Step, error) {
	f.wait(a.ID, "start")
	f.mu.Lock()
	defer f.mu.Unlock()
	at := f.get(a.ID)
	at.sent = append(at.sent, a)
	if o, ok := f.byToken[in.Token]; ok && !at.chosen {
		at.outcome = o
		at.chosen = true
	}
	at.starts++
	if at.started {
		return gateway.Step{}, fmt.Errorf("%w: start called twice", ErrOutOfOrder)
	}
	at.started = true
	if f.checksDevices {
		at.checking = true
		return deviceCheck(), nil
	}
	return at.authenticate(), nil
}

func (f *Fake) CheckDevices() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checksDevices = true
}

func (at *attempt) authenticate() gateway.Step {
	switch at.outcome {
	case ChallengeThenApprove, ChallengeFails, ChallengeOpenOnceThenApprove, ChallengeNeverAnswers:
		at.challenged = true
		return challenge()
	case PendingThenApprove, PendingThenChallenge, PendingTwiceThenApprove:
		at.pending = true
		return pending()
	default:
		at.passed = true
		return authenticated()
	}
}

func (f *Fake) HoldContinue(attemptID uuid.UUID) (reached <-chan struct{}, release func()) {
	return f.holdNext(attemptID, "continue")
}

func (f *Fake) Continue(_ context.Context, a gateway.Attempt) (gateway.Step, error) {
	f.wait(a.ID, "continue")
	f.mu.Lock()
	defer f.mu.Unlock()
	at := f.get(a.ID)
	at.sent = append(at.sent, a)
	at.continues++
	if at.checking {
		at.checking = false
		return at.authenticate(), nil
	}
	if at.pending {
		if at.outcome == PendingTwiceThenApprove && at.continues == 1 {
			return pending(), nil
		}
		at.pending = false
		if at.outcome == PendingThenChallenge {
			at.challenged = true
			return challenge(), nil
		}
		at.passed = true
		return authenticated(), nil
	}
	if !at.challenged && !at.passed {
		return gateway.Step{}, fmt.Errorf("%w: continue without a challenge", ErrOutOfOrder)
	}
	if at.outcome == ChallengeFails {
		step := failed(gateway.FailureAuthenticationFailed, "AUTHENTICATION_FAILED")
		step.Authentication = threeDSecure(ptr.To(gateway.AuthenticationFailed), ptr.To("00"))
		return step, nil
	}
	if at.outcome == ChallengeNeverAnswers {
		return challenge(), nil
	}
	if at.outcome == ChallengeOpenOnceThenApprove && at.continues == 1 {
		return challenge(), nil
	}
	at.passed = true
	return authenticated(), nil
}

func (f *Fake) Capture(ctx context.Context, a gateway.Attempt) (gateway.Step, error) {
	f.wait(a.ID, "capture")
	f.mu.Lock()
	at := f.get(a.ID)
	at.sent = append(at.sent, a)
	at.captureCalls++
	if !at.passed {
		f.mu.Unlock()
		return gateway.Step{}, fmt.Errorf("%w: capture without a passed authentication", ErrOutOfOrder)
	}
	at.captures++
	if at.captures > 1 {
		f.mu.Unlock()
		return gateway.Step{}, fmt.Errorf("%w: capture of attempt %s sent twice", ErrOutOfOrder, a.ID)
	}
	outcome := at.outcome
	switch outcome {
	case Approve, ChallengeThenApprove, ChallengeOpenOnceThenApprove, PendingThenApprove, PendingThenChallenge, PendingTwiceThenApprove, TimeoutAfterCharging:
		at.charges++
	}
	f.mu.Unlock()

	switch outcome {
	case Decline:
		return failed(gateway.FailureCardDeclined, "DECLINED"), nil
	case TimeoutAfterCharging, TimeoutThenDeclined:
		return gateway.Step{}, context.DeadlineExceeded
	case NeverAnswers:
		select {
		case <-ctx.Done():
			return gateway.Step{}, ctx.Err()
		case <-time.After(callTimeout):
			return gateway.Step{}, context.DeadlineExceeded
		}
	case CrashBeforeSending:
		return gateway.Step{}, fmt.Errorf("%w: dial tcp: connection refused", gateway.ErrNotSent)
	case NotFoundThenApprove:
		return gateway.Step{}, ErrConnectionReset
	default:
		return succeeded(), nil
	}
}

func (f *Fake) Status(_ context.Context, a gateway.Attempt) (gateway.Step, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	at := f.get(a.ID)
	at.statusCalls++
	if at.outcome == NotFoundThenApprove && at.statusCalls == 2 {
		at.charges++
	}

	switch {
	case at.charges > 0:
		return succeeded(), nil
	case (at.outcome == Decline || at.outcome == TimeoutThenDeclined) && at.started:
		return failed(gateway.FailureCardDeclined, "DECLINED"), nil
	default:
		return gateway.Step{}, gateway.ErrTransactionNotFound
	}
}

func (f *Fake) get(attemptID uuid.UUID) *attempt {
	at, ok := f.attempts[attemptID]
	if !ok {
		at = &attempt{holds: map[string]*hold{}}
		f.attempts[attemptID] = at
	}
	return at
}

func gatewayData() json.RawMessage {
	return json.RawMessage(`{"v":1}`)
}

func card() gateway.PaymentMethodDetails {
	return gateway.PaymentMethodDetails{Card: &gateway.CardDetails{
		Brand:    "visa",
		Last4:    "4242",
		ExpMonth: 12,
		ExpYear:  2030,
	}}
}

func challenge() gateway.Step {
	details := card()
	return gateway.Step{
		Status:               gateway.StatusRequiresAction,
		GatewayData:          gatewayData(),
		PaymentMethodDetails: &details,
		PendingCode:          "AUTHENTICATION_PENDING",
		Authentication:       threeDSecure(nil, nil),
		NextAction: &gateway.NextAction{FormPost: &gateway.FormPost{
			URL:    "https://acs.fake.gateway.test/challenge",
			Fields: map[string]string{"creq": "fake-creq"},
		}},
	}
}

func deviceCheck() gateway.Step {
	details := card()
	return gateway.Step{
		Status:               gateway.StatusRequiresAction,
		GatewayData:          gatewayData(),
		PaymentMethodDetails: &details,
		Authentication:       threeDSecure(nil, nil),
		NextAction: &gateway.NextAction{DeviceCheck: &gateway.DeviceCheck{
			URL:       "https://acs.fake.gateway.test/method",
			Fields:    map[string]string{"threeDSMethodData": "fake-method-data"},
			WaitLimit: gateway.MaxDeviceCheckWait,
		}},
	}
}

func pending() gateway.Step {
	details := card()
	return gateway.Step{Status: gateway.StatusProcessing, GatewayData: gatewayData(), PaymentMethodDetails: &details, PendingCode: "AUTHENTICATION_INITIATED", Authentication: threeDSecure(nil, nil)}
}

func authenticated() gateway.Step {
	details := card()
	return gateway.Step{
		Status:               gateway.StatusCapturing,
		GatewayData:          gatewayData(),
		PaymentMethodDetails: &details,
		Authentication:       threeDSecure(ptr.To(gateway.AuthenticationAuthenticated), ptr.To("05")),
	}
}

func succeeded() gateway.Step {
	return gateway.Step{Status: gateway.StatusSucceeded, GatewayData: gatewayData()}
}

func threeDSecure(status *gateway.AuthenticationStatus, eci *string) *gateway.Authentication {
	return &gateway.Authentication{Method: gateway.AuthenticationThreeDSecure, Status: status, ECI: eci}
}

func failed(code gateway.FailureCode, gatewayCode string) gateway.Step {
	return gateway.Step{
		Status:      gateway.StatusFailed,
		GatewayData: gatewayData(),
		Failure:     &gateway.Failure{Code: code, GatewayCode: gatewayCode},
	}
}

var _ gateway.Adapter = (*Fake)(nil)
