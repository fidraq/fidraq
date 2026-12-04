package gatewaytest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	TimeoutAfterCharging
	NeverAnswers
	CrashBeforeSending
	NotFoundThenApprove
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
	outcome     Outcome
	started     bool
	challenged  bool
	passed      bool
	charges     int
	statusCalls int
}

type Fake struct {
	mu       sync.Mutex
	attempts map[uuid.UUID]*attempt
}

func New() *Fake {
	return &Fake{attempts: map[uuid.UUID]*attempt{}}
}

func (f *Fake) Will(attemptID uuid.UUID, o Outcome) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.get(attemptID).outcome = o
}

func (f *Fake) Charges(attemptID uuid.UUID) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.get(attemptID).charges
}

func (f *Fake) Prepare(_ context.Context, intent gateway.Intent, method gateway.MethodType) (gateway.ClientConfig, error) {
	if method != gateway.MethodCard {
		return gateway.ClientConfig{}, fmt.Errorf("fake gateway does not offer %q", method)
	}
	return gateway.ClientConfig{Card: &gateway.CardConfig{
		ScriptURL: "https://fake.gateway.test/hosted-fields.js",
		Params:    map[string]string{"session": "fake_session_" + intent.ID.String()},
	}}, nil
}

func (f *Fake) Inspect(_ context.Context, _ gateway.Intent, token string) (gateway.PaymentMethodDetails, error) {
	if token == InvalidToken {
		return gateway.PaymentMethodDetails{}, gateway.ErrInvalidToken
	}
	return card(), nil
}

func (f *Fake) Start(_ context.Context, a gateway.Attempt, _ gateway.StartInput) (gateway.Step, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	at := f.get(a.ID)
	if at.started {
		return gateway.Step{}, fmt.Errorf("%w: start called twice", ErrOutOfOrder)
	}
	at.started = true

	if at.outcome != ChallengeThenApprove && at.outcome != ChallengeFails {
		at.passed = true
		return authenticated(), nil
	}
	at.challenged = true
	details := card()
	return gateway.Step{
		Status:               gateway.StatusRequiresAction,
		GatewayData:          gatewayData(),
		PaymentMethodDetails: &details,
		NextAction: &gateway.NextAction{FormPost: &gateway.FormPost{
			URL:    "https://acs.fake.gateway.test/challenge",
			Fields: map[string]string{"creq": "fake-creq"},
		}},
	}, nil
}

func (f *Fake) Continue(_ context.Context, a gateway.Attempt) (gateway.Step, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	at := f.get(a.ID)
	if !at.challenged {
		return gateway.Step{}, fmt.Errorf("%w: continue without a challenge", ErrOutOfOrder)
	}
	if at.outcome == ChallengeFails {
		return failed(gateway.FailureAuthenticationFailed, "AUTHENTICATION_FAILED"), nil
	}
	at.passed = true
	return authenticated(), nil
}

func (f *Fake) Capture(ctx context.Context, a gateway.Attempt) (gateway.Step, error) {
	f.mu.Lock()
	at := f.get(a.ID)
	if !at.passed {
		f.mu.Unlock()
		return gateway.Step{}, fmt.Errorf("%w: capture without a passed authentication", ErrOutOfOrder)
	}
	outcome := at.outcome
	if outcome == Approve || outcome == ChallengeThenApprove || outcome == TimeoutAfterCharging {
		at.charges++
	}
	f.mu.Unlock()

	switch outcome {
	case Decline:
		return failed(gateway.FailureCardDeclined, "DECLINED"), nil
	case TimeoutAfterCharging:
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
	case at.outcome == Decline && at.started:
		return failed(gateway.FailureCardDeclined, "DECLINED"), nil
	default:
		return gateway.Step{}, gateway.ErrTransactionNotFound
	}
}

func (f *Fake) get(attemptID uuid.UUID) *attempt {
	at, ok := f.attempts[attemptID]
	if !ok {
		at = &attempt{}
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

func authenticated() gateway.Step {
	details := card()
	return gateway.Step{
		Status:               gateway.StatusCapturing,
		GatewayData:          gatewayData(),
		PaymentMethodDetails: &details,
		Authentication: &gateway.Authentication{
			Method:         gateway.AuthenticationThreeDSecure,
			Status:         ptr.To(gateway.AuthenticationAuthenticated),
			ECI:            ptr.To("05"),
			LiabilityShift: ptr.To(true),
		},
	}
}

func succeeded() gateway.Step {
	return gateway.Step{Status: gateway.StatusSucceeded, GatewayData: gatewayData()}
}

func failed(code gateway.FailureCode, gatewayCode string) gateway.Step {
	return gateway.Step{
		Status:      gateway.StatusFailed,
		GatewayData: gatewayData(),
		Failure:     &gateway.Failure{Code: code, GatewayCode: gatewayCode},
	}
}

var _ gateway.Adapter = (*Fake)(nil)
