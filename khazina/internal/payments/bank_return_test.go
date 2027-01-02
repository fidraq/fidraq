package payments

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
)

type gatewayDown struct{ gateway.Adapter }

func (gatewayDown) Continue(context.Context, gateway.Attempt) (gateway.Step, error) {
	return gateway.Step{}, errors.New("gateway is down")
}

type gatewayHangs struct {
	gateway.Adapter
	until *time.Time
}

func (g gatewayHangs) Continue(ctx context.Context, _ gateway.Attempt) (gateway.Step, error) {
	*g.until, _ = ctx.Deadline()
	return gateway.Step{}, context.DeadlineExceeded
}

func (w *world) returned(a store.PaymentAttempt) store.PaymentAttempt {
	w.t.Helper()
	require.NoError(w.t, w.core.recordReturn(w.ctx, a.ID))
	return w.attempt(a.ID)
}

func (w *world) letTheWaitPass(id uuid.UUID) {
	w.t.Helper()
	w.exec("UPDATE payment_attempts SET expires_at = expires_at - INTERVAL '21 seconds', updated_at = updated_at - INTERVAL '21 seconds' WHERE id = $1", id)
}

func TestACustomerBackFromABankThatNeverAnswersCanPayAgainSoon(t *testing.T) {
	w := newWorld(t)
	intent, session := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeNeverAnswers)
	require.Equal(t, requiresAction, a.Status)

	back := w.returned(a)
	require.Equal(t, processing, back.Status)
	require.Nil(t, back.NextAction)
	require.WithinDuration(t, back.UpdatedAt.Add(20*time.Second), back.ExpiresAt, 0)

	asked, err := w.core.resume(w.ctx, a.ID, resumedByCustomer)
	require.NoError(t, err)
	require.Equal(t, processing, asked.Status, "the same unanswered challenge never sends the customer back to the bank")
	require.Equal(t, back.ExpiresAt, asked.ExpiresAt)

	w.letTheWaitPass(a.ID)
	ended, err := w.core.currentAttempt(w.ctx, w.attempt(a.ID))
	require.NoError(t, err)
	require.Equal(t, failed, ended.Status)
	require.Equal(t, "authentication_unavailable", ptr.Deref(ended.FailureCode))
	require.Equal(t, "AUTHENTICATION_PENDING", ptr.Deref(ended.GatewayFailureCode), "what the gateway last said")
	require.Equal(t, store.AuthenticationMethodThreeDSecure, ptr.Deref(ended.AuthenticationMethod))
	require.Equal(t, store.AuthenticationStatusUnavailable, ptr.Deref(ended.AuthenticationStatus))
	require.Equal(t, store.CheckoutSessionStatusOpen, w.session(session.ID).Status)
	require.Equal(t, store.PaymentIntentStatusRequiresPaymentMethod, w.intent(intent.ID).Status)

	second := w.pay(intent.ID, gatewaytest.ChallengeThenApprove)
	require.Equal(t, succeeded, second.Status)
	require.Zero(t, w.fake.Captures(a.ID))
	require.Equal(t, 1, w.fake.Charges(second.ID))
}

func TestReturningAgainNeverBuysMoreTime(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeNeverAnswers)
	first := w.returned(a)
	w.exec("UPDATE payment_attempts SET expires_at = expires_at - INTERVAL '5 seconds', updated_at = updated_at - INTERVAL '5 seconds' WHERE id = $1", a.ID)
	moved := w.attempt(a.ID)

	for range 3 {
		again := w.returned(a)
		require.Equal(t, moved.ExpiresAt, again.ExpiresAt)
		require.Equal(t, first.Version, again.Version)
		_, err := w.core.resume(w.ctx, a.ID, resumedByCustomer)
		require.NoError(t, err)
		require.Equal(t, moved.ExpiresAt, w.attempt(a.ID).ExpiresAt)
		first = w.attempt(a.ID)
	}
}

func TestAReturnNeverMovesTheEndLater(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeNeverAnswers)
	soon := w.now().Add(8 * time.Second)
	w.exec("UPDATE payment_attempts SET expires_at = $2 WHERE id = $1", a.ID, soon)

	require.WithinDuration(t, soon, w.returned(a).ExpiresAt, 0)
}

func TestOnlyTheReturnStartsTheShortWait(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeNeverAnswers)

	for _, by := range []resumer{resumedByServer, resumedByCustomer} {
		got, err := w.core.resume(w.ctx, a.ID, by)
		require.NoError(t, err)
		require.Equal(t, requiresAction, got.Status, "the customer may still be reading the bank's SMS")
		require.Equal(t, a.ExpiresAt, got.ExpiresAt)
	}
	require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, CheckAttemptArgs{AttemptID: a.ID}))
	got := w.attempt(a.ID)
	require.Equal(t, requiresAction, got.Status)
	require.Equal(t, a.ExpiresAt, got.ExpiresAt)

	w.exec("UPDATE payment_attempts SET expires_at = $2 WHERE id = $1", a.ID, w.now())
	require.NoError(t, w.core.expireAttempt(w.ctx, a.ID))
	require.Equal(t, expired, w.attempt(a.ID).Status, "a customer who never came back ends as before")
}

func TestACustomerWhoNeverCameBackIsStillPaidFromTheBankApp(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	w.exec("UPDATE payment_attempts SET updated_at = updated_at - INTERVAL '10 minutes', expires_at = $2 WHERE id = $1", a.ID, w.now().Add(time.Minute))

	require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, CheckAttemptArgs{AttemptID: a.ID}))

	require.Equal(t, succeeded, w.attempt(a.ID).Status)
	require.Equal(t, 1, w.fake.Charges(a.ID))
}

func TestAReturnChangesNothingButAnOpenChallenge(t *testing.T) {
	t.Run("a device check", func(t *testing.T) {
		w := newWorld(t)
		w.fake.CheckDevices()
		intent, _ := w.checkout()
		a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
		require.Equal(t, a, w.returned(a), "the customer has not been to the bank yet")
	})
	t.Run("an attempt not started", func(t *testing.T) {
		w := newWorld(t)
		intent, _ := w.checkout()
		a, err := w.insert(intent.ID)
		require.NoError(t, err)
		require.Equal(t, a, w.returned(a))
	})
	for name, outcome := range map[string]gatewaytest.Outcome{
		"a payment at the gateway": gatewaytest.TimeoutAfterCharging,
		"a paid one":               gatewaytest.Approve,
		"a failed one":             gatewaytest.Decline,
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			intent, _ := w.checkout()
			a := w.pay(intent.ID, outcome)
			require.Equal(t, a, w.returned(a))
		})
	}
}

func TestAGatewayThatHangsAfterTheReturnIsAskedOnlyUntilTheWaitIsOver(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	w.returned(a)
	w.exec("UPDATE payment_attempts SET expires_at = expires_at - INTERVAL '5 seconds', updated_at = updated_at - INTERVAL '5 seconds' WHERE id = $1", a.ID)

	var until time.Time
	got, err := w.coreWith(gatewayHangs{w.fake, &until}).resume(w.ctx, a.ID, resumedByCustomer)
	require.ErrorIs(t, err, ErrGateway)
	require.Equal(t, processing, got.Status)
	require.False(t, until.IsZero(), "the read has a limit")
	require.LessOrEqual(t, time.Until(until), 15*time.Second, "the read gets what is left of the wait, not a fresh 20 seconds")

	w.letTheWaitPass(a.ID)
	ended, err := w.core.currentAttempt(w.ctx, w.attempt(a.ID))
	require.NoError(t, err)
	require.Equal(t, failed, ended.Status)
}

func TestAGatewayThatIsDownAfterTheReturnEndsTheTryToo(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	w.returned(a)
	down := w.coreWith(gatewayDown{w.fake})
	down.events = testEvents{}

	_, err := down.resume(w.ctx, a.ID, resumedByCustomer)
	require.ErrorIs(t, err, ErrGateway)
	require.Equal(t, processing, w.attempt(a.ID).Status)

	w.letTheWaitPass(a.ID)
	got, err := down.resume(w.ctx, a.ID, resumedByCustomer)
	require.NoError(t, err)
	require.Equal(t, failed, got.Status)
	require.Equal(t, "authentication_unavailable", ptr.Deref(got.FailureCode))
	require.Zero(t, w.fake.Captures(a.ID))
}

func TestAnApprovalInsideTheWaitStillPays(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeOpenOnceThenApprove)
	w.returned(a)
	first, err := w.core.resume(w.ctx, a.ID, resumedByCustomer)
	require.NoError(t, err)
	require.Equal(t, processing, first.Status)

	got, err := w.core.resume(w.ctx, a.ID, resumedByCustomer)

	require.NoError(t, err)
	require.Equal(t, succeeded, got.Status)
	require.Nil(t, got.GatewayFailureCode)
	require.Equal(t, 1, w.fake.Charges(a.ID))
}

func TestAnApprovalThatArrivesAfterTheWaitIsNeverCharged(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	w.returned(a)

	reached, release := w.fake.HoldContinue(a.ID)
	late := make(chan store.PaymentAttempt, 1)
	go func() {
		got, err := w.core.resume(w.ctx, a.ID, resumedByCustomer)
		assert.NoError(t, err)
		late <- got
	}()
	<-reached
	w.letTheWaitPass(a.ID)
	ended, err := w.core.currentAttempt(w.ctx, w.attempt(a.ID))
	require.NoError(t, err)
	require.Equal(t, failed, ended.Status)
	second := w.pay(intent.ID, gatewaytest.Approve)
	require.Equal(t, succeeded, second.Status)

	release()
	require.Equal(t, failed, (<-late).Status)
	for _, by := range []resumer{resumedByServer, resumedByCustomer} {
		_, err := w.core.resume(w.ctx, a.ID, by)
		require.NoError(t, err)
	}
	require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, CheckAttemptArgs{AttemptID: a.ID}))
	require.Equal(t, failed, w.attempt(a.ID).Status)
	require.Zero(t, w.fake.Captures(a.ID), "nothing revives a try that ended")
	require.Equal(t, 1, w.fake.Charges(second.ID))
}

func TestAnApprovalReadAfterTheWaitEndsTheTryUncharged(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	w.returned(a)
	reached, release := w.fake.HoldContinue(a.ID)
	late := make(chan store.PaymentAttempt, 1)
	go func() {
		got, err := w.core.resume(w.ctx, a.ID, resumedByCustomer)
		assert.NoError(t, err)
		late <- got
	}()
	<-reached
	w.letTheWaitPass(a.ID)

	release()

	require.Equal(t, failed, (<-late).Status, "the page may already have told the customer to pay again")
	require.Zero(t, w.fake.Captures(a.ID))
}

func TestATryOnItsWayToBeingChargedIsNeverEndedByTheWait(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	w.returned(a)

	reached, release := w.fake.HoldCapture(a.ID)
	paid := make(chan store.PaymentAttempt, 1)
	go func() {
		got, err := w.core.resume(w.ctx, a.ID, resumedByCustomer)
		assert.NoError(t, err)
		paid <- got
	}()
	<-reached
	w.letTheWaitPass(a.ID)
	require.Equal(t, capturing, w.returned(a).Status)
	require.NoError(t, w.core.expireAttempt(w.ctx, a.ID))
	require.Equal(t, capturing, w.attempt(a.ID).Status)
	_, err := w.insert(intent.ID)
	var active *ActiveAttemptError
	require.ErrorAs(t, err, &active, "no second try while the first may still be charged")

	release()
	require.Equal(t, succeeded, (<-paid).Status)
	require.Equal(t, 1, w.fake.Charges(a.ID))
}

func TestReturnsPollsSweepsAndCancelsTogetherChargeAtMostOnce(t *testing.T) {
	w := newWorld(t)
	for round := range 12 {
		intent, _ := w.checkout()
		a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
		possible := []store.PaymentAttemptStatus{succeeded, canceled}
		if round%2 == 1 {
			w.returned(a)
			w.exec("UPDATE payment_attempts SET expires_at = $2 WHERE id = $1", a.ID, w.now().Add(time.Duration(round*3)*time.Millisecond))
			possible = append(possible, failed)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 3 {
			for _, do := range []func() error{
				func() error { return w.core.recordReturn(w.ctx, a.ID) },
				func() error { _, err := w.core.resume(w.ctx, a.ID, resumedByCustomer); return err },
				func() error { _, err := w.core.resume(w.ctx, a.ID, resumedByServer); return err },
				func() error { return w.core.expireAttempt(w.ctx, a.ID) },
				func() error {
					_, err := w.core.cancelAttempt(w.ctx, a.ID)
					if _, busy := errors.AsType[*ActiveAttemptError](err); busy {
						return nil
					}
					return err
				},
			} {
				wg.Go(func() {
					<-start
					assert.NoError(t, do())
				})
			}
		}
		close(start)
		wg.Wait()

		got := w.attempt(a.ID)
		require.Contains(t, possible, got.Status)
		charges := 0
		if got.Status == succeeded {
			charges = 1
		}
		require.Equal(t, charges, w.fake.Captures(a.ID))
	}
}

func TestAClosedPageStillGetsALookAndAnEnd(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeNeverAnswers)
	back := w.returned(a)
	checks := queued(t, w, CheckAttemptArgs{}.Kind())
	require.Len(t, checks, 1)
	require.WithinDuration(t, back.UpdatedAt.Add(10*time.Second), checks[0].ScheduledAt, time.Second)

	require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, CheckAttemptArgs{AttemptID: a.ID}))
	w.letTheWaitPass(a.ID)
	require.NoError(t, work(t, w.ctx, &expiryDue{c: w.core}, ExpiryDueArgs{}))
	require.Len(t, queued(t, w, ExpireAttemptArgs{}.Kind()), 1)
	require.NoError(t, work(t, w.ctx, &expireAttempt{c: w.core}, ExpireAttemptArgs{AttemptID: a.ID}))
	require.Equal(t, failed, w.attempt(a.ID).Status)
}

func TestAReturnGetsItsOwnLookEvenWhenACheckIsAlreadyQueuedOrRunning(t *testing.T) {
	for _, state := range []string{"scheduled", "running"} {
		t.Run(state, func(t *testing.T) {
			w := newWorld(t)
			intent, _ := w.checkout()
			a := w.started(intent.ID, gatewaytest.ChallengeOpenOnceThenApprove)
			require.NoError(t, w.core.queueAt(w.ctx, CheckAttemptArgs{AttemptID: a.ID}, w.now().Add(time.Second)))
			if state == "running" {
				w.exec("UPDATE river.river_job SET state = 'running', attempted_at = now() WHERE kind = $1", CheckAttemptArgs{}.Kind())
			}

			back := w.returned(a)
			w.returned(a)
			require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, CheckAttemptArgs{AttemptID: a.ID}))
			require.Equal(t, processing, w.attempt(a.ID).Status, "the earlier check finds no answer yet")

			checks := queued(t, w, CheckAttemptArgs{}.Kind())
			require.Len(t, checks, 2, "one look for the return, however often the customer returns")
			look := checks[1]
			require.WithinDuration(t, back.ExpiresAt.Add(-10*time.Second), look.ScheduledAt, time.Second)
			var args CheckAttemptArgs
			require.NoError(t, json.Unmarshal([]byte(look.Args), &args))
			require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, args))
			require.Equal(t, succeeded, w.attempt(a.ID).Status)
			require.Equal(t, 1, w.fake.Charges(a.ID))
		})
	}
}

func TestARecordedReturnSurvivesTheCustomerClosingTheirTab(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeNeverAnswers)
	gone, leave := context.WithCancel(w.ctx)
	leave()

	require.NoError(t, w.core.recordReturn(gone, a.ID))
	require.Equal(t, processing, w.attempt(a.ID).Status)
}

func TestAnEndedWaitStillCountsAsATry(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	for range maxAttemptsPerIntent {
		a := w.started(intent.ID, gatewaytest.ChallengeNeverAnswers)
		w.returned(a)
		w.letTheWaitPass(a.ID)
		require.NoError(t, w.core.expireAttempt(w.ctx, a.ID))
	}
	_, err := w.insert(intent.ID)
	require.ErrorIs(t, err, ErrRateLimited)
}

func TestAnUnansweredPaymentEndsAsFailedAtItsUsualTime(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.PendingTwiceThenApprove)
	require.Equal(t, processing, a.Status)
	require.False(t, backFromBank(a))
	w.exec("UPDATE payment_attempts SET expires_at = $2 WHERE id = $1", a.ID, w.now())

	require.NoError(t, w.core.expireAttempt(w.ctx, a.ID))

	got := w.attempt(a.ID)
	require.Equal(t, failed, got.Status)
	require.Equal(t, "authentication_unavailable", ptr.Deref(got.FailureCode))
}
