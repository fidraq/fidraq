package gatewaytest_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
)

func TestFakeStepsAreValid(t *testing.T) {
	outcomes := map[string]gatewaytest.Outcome{
		"approve":                gatewaytest.Approve,
		"decline":                gatewaytest.Decline,
		"challenge then approve": gatewaytest.ChallengeThenApprove,
		"challenge fails":        gatewaytest.ChallengeFails,
		"pending then approve":   gatewaytest.PendingThenApprove,
		"pending then challenge": gatewaytest.PendingThenChallenge,
		"pending twice":          gatewaytest.PendingTwiceThenApprove,
	}
	for name, outcome := range outcomes {
		t.Run(name, func(t *testing.T) {
			f := gatewaytest.New()
			a := gateway.Attempt{ID: uuid.New()}
			f.Will(a.ID, outcome)
			ctx := context.Background()

			step, err := f.Start(ctx, a, gateway.StartInput{})
			require.NoError(t, err)
			require.NoError(t, step.Validate())
			for step.Status == gateway.StatusRequiresAction || step.Status == gateway.StatusProcessing {
				step, err = f.Continue(ctx, a)
				require.NoError(t, err)
				require.NoError(t, step.Validate())
			}
			if step.Status != gateway.StatusCapturing {
				return
			}
			step, err = f.Capture(ctx, a)
			require.NoError(t, err)
			require.NoError(t, step.Validate())
			status, err := f.Status(ctx, a)
			require.NoError(t, err)
			require.NoError(t, status.Validate())
			require.Equal(t, step.Status, status.Status)
		})
	}
}

func TestFakeLedger(t *testing.T) {
	ctx := context.Background()
	start := func(t *testing.T, f *gatewaytest.Fake, o gatewaytest.Outcome) gateway.Attempt {
		a := gateway.Attempt{ID: uuid.New()}
		f.Will(a.ID, o)
		_, err := f.Start(ctx, a, gateway.StartInput{})
		require.NoError(t, err)
		return a
	}

	t.Run("timeout after charging leaves a charge to find", func(t *testing.T) {
		f := gatewaytest.New()
		a := start(t, f, gatewaytest.TimeoutAfterCharging)
		_, err := f.Capture(ctx, a)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, 1, f.Charges(a.ID))
		step, err := f.Status(ctx, a)
		require.NoError(t, err)
		require.Equal(t, gateway.StatusSucceeded, step.Status)
	})

	t.Run("crash before sending charges nothing and says so", func(t *testing.T) {
		f := gatewaytest.New()
		a := start(t, f, gatewaytest.CrashBeforeSending)
		_, err := f.Capture(ctx, a)
		require.ErrorIs(t, err, gateway.ErrNotSent)
		require.Equal(t, 0, f.Charges(a.ID))
		_, err = f.Status(ctx, a)
		require.ErrorIs(t, err, gateway.ErrTransactionNotFound)
	})

	t.Run("not found then approve", func(t *testing.T) {
		f := gatewaytest.New()
		a := start(t, f, gatewaytest.NotFoundThenApprove)
		_, err := f.Capture(ctx, a)
		require.ErrorIs(t, err, gatewaytest.ErrConnectionReset)
		require.NotErrorIs(t, err, gateway.ErrNotSent)
		_, err = f.Status(ctx, a)
		require.ErrorIs(t, err, gateway.ErrTransactionNotFound)
		step, err := f.Status(ctx, a)
		require.NoError(t, err)
		require.Equal(t, gateway.StatusSucceeded, step.Status)
		require.Equal(t, 1, f.Charges(a.ID))
	})

	t.Run("never answers times out on its own even without a deadline", func(t *testing.T) {
		f := gatewaytest.New()
		a := start(t, f, gatewaytest.NeverAnswers)
		_, err := f.Capture(context.WithoutCancel(ctx), a)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, 0, f.Charges(a.ID))
	})

	t.Run("a challenge must be passed before capture", func(t *testing.T) {
		f := gatewaytest.New()
		a := start(t, f, gatewaytest.ChallengeThenApprove)
		_, err := f.Capture(ctx, a)
		require.ErrorIs(t, err, gatewaytest.ErrOutOfOrder)
		require.Equal(t, 0, f.Charges(a.ID))
		_, err = f.Continue(ctx, a)
		require.NoError(t, err)
		_, err = f.Capture(ctx, a)
		require.NoError(t, err)
		require.Equal(t, 1, f.Charges(a.ID))
	})

	t.Run("never answers honours the deadline", func(t *testing.T) {
		f := gatewaytest.New()
		a := start(t, f, gatewaytest.NeverAnswers)
		deadline, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		defer cancel()
		_, err := f.Capture(deadline, a)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, 0, f.Charges(a.ID))
	})

	t.Run("a second capture is refused whatever the outcome", func(t *testing.T) {
		for _, o := range []gatewaytest.Outcome{gatewaytest.Approve, gatewaytest.Decline, gatewaytest.TimeoutThenDeclined} {
			f := gatewaytest.New()
			a := start(t, f, o)
			_, _ = f.Capture(ctx, a)
			charges := f.Charges(a.ID)
			_, err := f.Capture(ctx, a)
			require.ErrorIs(t, err, gatewaytest.ErrOutOfOrder)
			require.Equal(t, charges, f.Charges(a.ID))
		}
	})

	t.Run("out of order calls are refused", func(t *testing.T) {
		f := gatewaytest.New()
		a := gateway.Attempt{ID: uuid.New()}
		_, err := f.Capture(ctx, a)
		require.ErrorIs(t, err, gatewaytest.ErrOutOfOrder)
		_, err = f.Continue(ctx, a)
		require.ErrorIs(t, err, gatewaytest.ErrOutOfOrder)
		start(t, f, gatewaytest.Approve)
		_, err = f.Start(ctx, a, gateway.StartInput{})
		require.NoError(t, err)
		_, err = f.Start(ctx, a, gateway.StartInput{})
		require.ErrorIs(t, err, gatewaytest.ErrOutOfOrder)
	})

	t.Run("an invalid token is refused before any attempt", func(t *testing.T) {
		f := gatewaytest.New()
		_, err := f.Inspect(ctx, gateway.Intent{}, gatewaytest.InvalidToken)
		require.ErrorIs(t, err, gateway.ErrInvalidToken)
		details, err := f.Inspect(ctx, gateway.Intent{}, "tok_ok")
		require.NoError(t, err)
		require.NoError(t, details.Validate())
	})

	t.Run("callers cannot change the fake's card", func(t *testing.T) {
		f := gatewaytest.New()
		first, err := f.Inspect(ctx, gateway.Intent{}, "tok")
		require.NoError(t, err)
		first.Card.Country = "SA"
		second, err := f.Inspect(ctx, gateway.Intent{}, "tok")
		require.NoError(t, err)
		require.Empty(t, second.Card.Country)
	})
}
