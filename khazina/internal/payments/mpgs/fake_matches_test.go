package mpgs_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
)

type stepShape struct {
	Status         gateway.Status
	NextAction     string
	FailureCode    gateway.FailureCode
	GatewayCode    string
	AuthMethod     gateway.AuthenticationMethod
	AuthStatus     *gateway.AuthenticationStatus
	HasECI         bool
	LiabilityShift *bool
	PendingCode    string
	Error          string
}

var knownErrors = []error{gateway.ErrTransactionNotFound, gateway.ErrInvalidCredentials, gateway.ErrInvalidToken, gateway.ErrNotSent}

func shapeOf(s gateway.Step, err error) stepShape {
	if err != nil {
		for _, known := range knownErrors {
			if errors.Is(err, known) {
				return stepShape{Error: known.Error()}
			}
		}
		return stepShape{Error: "unexpected: " + err.Error()}
	}
	shape := stepShape{Status: s.Status, PendingCode: s.PendingCode}
	if s.NextAction != nil {
		shape.NextAction = s.NextAction.Kind()
	}
	if s.Failure != nil {
		shape.FailureCode = s.Failure.Code
		shape.GatewayCode = s.Failure.GatewayCode
	}
	if s.Authentication != nil {
		shape.AuthMethod = s.Authentication.Method
		shape.AuthStatus = s.Authentication.Status
		shape.HasECI = s.Authentication.ECI != nil
		shape.LiabilityShift = s.Authentication.LiabilityShift
	}
	return shape
}

func TestFakeMatchesRecordedReality(t *testing.T) {
	for name, outcome := range map[string]gatewaytest.Outcome{
		"frictionless_approved":     gatewaytest.Approve,
		"pay_declined":              gatewaytest.Decline,
		"challenge_authenticated":   gatewaytest.ChallengeThenApprove,
		"challenge_unauthenticated": gatewaytest.ChallengeFails,
		"challenge_cancelled":       gatewaytest.ChallengeFails,
		"challenge_server_error":    gatewaytest.ChallengeNeverAnswers,
		"challenge_policy_error":    gatewaytest.ChallengeNeverAnswers,
		"capture_not_found":         gatewaytest.Approve,
	} {
		t.Run(name, func(t *testing.T) {
			sc := scenarioNamed(t, name)
			real, _ := replayScenario(t, sc)

			fake := gatewaytest.New()
			fake.CheckDevices()
			at := newAttempt(loadFixture(t, name).AttemptID, "")
			fake.Will(at.ID, outcome)
			ctx := context.Background()
			compared := 0
			for i, c := range sc.calls {
				if !c.vsFake {
					continue
				}
				var step gateway.Step
				var err error
				switch c.do {
				case start:
					step, err = fake.Start(ctx, at, gateway.StartInput{Token: "tok"})
				case resume:
					step, err = fake.Continue(ctx, at)
				case capture:
					step, err = fake.Capture(ctx, at)
				case status:
					step, err = fake.Status(ctx, at)
				default:
					t.Fatalf("no fake call for %s", c.do)
				}
				require.Equal(t, shapeOf(real[i].step, real[i].err), shapeOf(step, err), "%s, call %d (%s)", name, i, c.do)
				compared++
			}
			require.GreaterOrEqual(t, compared, 2)
		})
	}
}

func TestFakeCapabilitiesLookLikeRecordedOnes(t *testing.T) {
	real, _ := replayScenario(t, scenarioNamed(t, "capabilities"))
	fake, err := gatewaytest.New().Capabilities(context.Background())
	require.NoError(t, err)

	for _, brand := range fake.CardBrands {
		require.Contains(t, real[0].caps.CardBrands, brand)
	}
	for _, currency := range fake.Currencies {
		require.Contains(t, real[0].caps.Currencies, currency)
	}

	refused, _ := replayScenario(t, scenarioNamed(t, "wrong_password"))
	f := gatewaytest.New()
	f.RefuseCredentials()
	_, err = f.Capabilities(context.Background())
	require.Equal(t, shapeOf(gateway.Step{}, refused[0].err), shapeOf(gateway.Step{}, err))
}
