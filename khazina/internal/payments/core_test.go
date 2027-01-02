package payments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	identitystore "github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
	"github.com/fidraq/fidraq/khazina/internal/testutil/seed"
)

type resolver struct {
	adapter gateway.Adapter
}

func (r resolver) ClientAssets(store.Gateway) (gateway.ClientAssets, error) {
	return gateway.ClientAssets{Origins: []string{"https://gateway.fidraq.test"}, Scripts: []string{"https://gateway.fidraq.test/hosted-fields.js"}}, nil
}

func (r resolver) Adapter(context.Context, store.Gateway) (gateway.Adapter, error) {
	return r.adapter, nil
}

type statusDown struct {
	*gatewaytest.Fake
}

func (statusDown) Status(context.Context, gateway.Attempt) (gateway.Step, error) {
	return gateway.Step{}, errors.New("gateway is down")
}

type world struct {
	t       *testing.T
	ctx     context.Context
	db      testutil.TestDB
	q       *store.Queries
	seed    *seed.Seed
	fake    *gatewaytest.Fake
	core    *core
	account identitystore.Account
	gateway store.Gateway
}

func newWorld(t *testing.T) *world {
	db := testutil.SetupIsolatedDB(t)
	s := seed.New(t, db.Pool)
	account := s.Account()
	fake := gatewaytest.New()
	q := store.New(db.Pool)
	return &world{
		t:       t,
		ctx:     context.Background(),
		db:      db,
		q:       q,
		seed:    s,
		fake:    fake,
		core:    &core{db: db.Pool, queries: q, accounts: identity.NewAccounts(db.Pool), jobs: testutil.Jobs(t, db.Pool), gateways: resolver{adapter: fake}, checkoutURL: "https://checkout.fidraq.test", secrets: testSecrets, events: testEvents{}},
		account: account,
		gateway: s.Gateway(account.ID, store.EnvironmentTest),
	}
}

func (w *world) checkout() (store.PaymentIntent, store.CheckoutSession) {
	intent := w.seed.PaymentIntent(w.account.ID, store.EnvironmentTest)
	return intent, w.seed.Session(intent)
}

func (w *world) insert(intentID uuid.UUID) (store.PaymentAttempt, error) {
	return w.core.insertAttempt(w.ctx, newAttempt{
		IntentID:       intentID,
		GatewayID:      w.gateway.ID,
		Method:         store.PaymentMethodTypeCard,
		PayerIP:        netip.MustParseAddr("212.26.0.1"),
		PayerUserAgent: "test",
		IdempotencyKey: uuid.NewString(),
		RequestHash:    make([]byte, 32),
	})
}

func (w *world) started(intentID uuid.UUID, o gatewaytest.Outcome) store.PaymentAttempt {
	w.t.Helper()
	a, err := w.insert(intentID)
	require.NoError(w.t, err)
	w.fake.Will(a.ID, o)
	a, err = w.core.start(w.ctx, a.ID, gateway.StartInput{Token: "tok"})
	require.NoError(w.t, err)
	return a
}

func (w *world) pay(intentID uuid.UUID, o gatewaytest.Outcome) store.PaymentAttempt {
	w.t.Helper()
	a := w.started(intentID, o)
	if a.Status != requiresAction {
		return a
	}
	a, err := w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(w.t, err)
	return a
}

func (w *world) call(a store.PaymentAttempt) call {
	return call{attempt: a, adapter: w.fake, input: gateway.Attempt{ID: a.ID, IntentID: a.PaymentIntentID}}
}

func (w *world) attempt(id uuid.UUID) store.PaymentAttempt {
	w.t.Helper()
	a, err := w.q.GetPaymentAttempt(w.ctx, id)
	require.NoError(w.t, err)
	return a
}

func (w *world) intent(id uuid.UUID) store.PaymentIntent {
	w.t.Helper()
	i, err := w.q.GetPaymentIntent(w.ctx, id)
	require.NoError(w.t, err)
	return i
}

func (w *world) session(id uuid.UUID) store.CheckoutSession {
	w.t.Helper()
	s, err := w.q.GetCheckoutSession(w.ctx, id)
	require.NoError(w.t, err)
	return s
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	_, err := w.db.Pool.Exec(w.ctx, sql, args...)
	require.NoError(w.t, err)
}

func (w *world) now() time.Time {
	w.t.Helper()
	now, err := w.q.Now(w.ctx)
	require.NoError(w.t, err)
	return now
}

func TestTheGatewayIsAskedForTheIntentsAmount(t *testing.T) {
	w := newWorld(t)
	intent := w.seed.PaymentIntent(w.account.ID, store.EnvironmentTest)
	w.exec("UPDATE payment_intents SET amount_minor = 12345, external_id = 'order-77' WHERE id = $1", intent.ID)
	w.seed.Session(intent)

	a := w.pay(intent.ID, gatewaytest.ChallengeThenApprove)

	require.Equal(t, succeeded, a.Status)
	sent := w.fake.Sent(a.ID)
	require.Len(t, sent, 3, "start, continue after the challenge, capture")
	for _, call := range sent {
		require.Equal(t, a.ID, call.ID)
		require.Equal(t, intent.ID, call.IntentID)
		require.EqualValues(t, 12345, call.AmountMinor)
		require.Equal(t, intent.Currency, call.Currency)
		require.Equal(t, "order-77", call.Reference)
		require.Equal(t, "212.26.0.1", call.PayerIP.String())
	}
}

func TestTheMoveTableKeepsMoneySafe(t *testing.T) {
	all := []store.PaymentAttemptStatus{created, requiresAction, processing, capturing, succeeded, failed, expired, canceled}
	for _, to := range all {
		for _, final := range []store.PaymentAttemptStatus{succeeded, failed, expired, canceled} {
			require.False(t, canMove(final, to), "a final attempt never moves: %s -> %s", final, to)
		}
		if to != succeeded && to != failed {
			require.False(t, canMove(capturing, to), "only the gateway's answer ends a capture: capturing -> %s", to)
		}
		require.False(t, canMove(to, created), "nothing goes back to created: %s -> created", to)
		if !isOpen(to) {
			continue
		}
		require.False(t, canMove(capturing, to), "a capture never reopens: capturing -> %s", to)
	}
	for _, from := range all {
		if canMove(from, capturing) {
			require.True(t, isOpen(from), "only an open attempt starts capturing: %s", from)
		}
		if canMove(from, succeeded) {
			require.Equal(t, capturing, from, "only a capture succeeds")
		}
	}
	for _, open := range []store.PaymentAttemptStatus{created, requiresAction, processing} {
		for _, end := range []store.PaymentAttemptStatus{failed, expired, canceled, capturing} {
			require.True(t, canMove(open, end), "an open attempt can always end or capture: %s -> %s", open, end)
		}
	}
}

func TestFrictionlessPaymentSucceeds(t *testing.T) {
	w := newWorld(t)
	intent, session := w.checkout()

	a := w.pay(intent.ID, gatewaytest.Approve)

	require.Equal(t, succeeded, a.Status)
	require.Equal(t, 1, w.fake.Charges(a.ID))
	require.Equal(t, a.ID.String(), ptr.Deref(a.GatewayReference), "an MPGS attempt's order id is its own id, so the merchant can find it in the bank's portal")
	require.NotNil(t, a.CapturingAt)
	require.Equal(t, store.AuthenticationMethodThreeDSecure, ptr.Deref(a.AuthenticationMethod))
	require.Equal(t, store.AuthenticationStatusAuthenticated, ptr.Deref(a.AuthenticationStatus))
	require.Equal(t, "05", *a.ECI)
	require.JSONEq(t, `{"card":{"brand":"visa","last4":"4242","exp_month":12,"exp_year":2030}}`, string(a.PaymentMethodDetails))
	paid := w.intent(intent.ID)
	require.Equal(t, store.PaymentIntentStatusSucceeded, paid.Status)
	require.NotNil(t, paid.SucceededAt)
	done := w.session(session.ID)
	require.Equal(t, store.CheckoutSessionStatusComplete, done.Status)
	require.NotNil(t, done.CompletedAt)
}

func TestChallengeThenApprove(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()

	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	require.Equal(t, requiresAction, a.Status)
	require.Equal(t, store.PaymentIntentStatusRequiresAction, w.intent(intent.ID).Status)
	var next gateway.NextAction
	require.NoError(t, json.Unmarshal(a.NextAction, &next))
	require.Equal(t, "form_post", next.Kind())

	a, err := w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(t, err)
	require.Equal(t, succeeded, a.Status)
	require.Nil(t, a.NextAction)
	require.Equal(t, 1, w.fake.Charges(a.ID))
}

func TestDeclineLetsTheCustomerRetry(t *testing.T) {
	w := newWorld(t)
	intent, session := w.checkout()

	a := w.pay(intent.ID, gatewaytest.Decline)

	require.Equal(t, failed, a.Status)
	require.Equal(t, "card_declined", *a.FailureCode)
	require.Equal(t, "DECLINED", *a.GatewayFailureCode)
	require.Equal(t, store.PaymentIntentStatusRequiresPaymentMethod, w.intent(intent.ID).Status)
	require.Equal(t, store.CheckoutSessionStatusOpen, w.session(session.ID).Status)

	again := w.pay(intent.ID, gatewaytest.Approve)
	require.Equal(t, succeeded, again.Status)
}

func TestFailedChallengeChargesNothing(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()

	a := w.pay(intent.ID, gatewaytest.ChallengeFails)

	require.Equal(t, failed, a.Status)
	require.Equal(t, "authentication_failed", *a.FailureCode)
	require.Zero(t, w.fake.Captures(a.ID), "no capture call is ever sent")
}

func TestConcurrentContinuesChargeOnce(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			_, err := w.core.resume(w.ctx, a.ID, resumedByServer)
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	require.Equal(t, 1, w.fake.Captures(a.ID), "exactly one capture call is sent")
	require.Equal(t, 1, w.fake.Charges(a.ID))
	require.Equal(t, succeeded, w.attempt(a.ID).Status)
}

func TestAStillOpenChallengeNeverHidesTheBrowsersPassedOne(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeOpenOnceThenApprove)

	reached, release := w.fake.HoldContinue(a.ID)
	browser := make(chan store.PaymentAttempt, 1)
	go func() {
		got, err := w.core.resume(w.ctx, a.ID, resumedByServer)
		assert.NoError(t, err)
		browser <- got
	}()
	<-reached

	asked, err := w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(t, err)
	require.Equal(t, requiresAction, asked.Status, "the job asked first and the customer was still on the bank page")

	release()
	got := <-browser
	require.Equal(t, succeeded, got.Status, "the browser's passed challenge still counts after the job wrote")
	require.Equal(t, 1, w.fake.Captures(a.ID))
	require.Equal(t, succeeded, w.attempt(a.ID).Status)
}

func TestALateReadyToChargeAnswerNeverChargesTwice(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	asked := w.started(intent.ID, gatewaytest.ChallengeThenApprove)

	reached, release := w.fake.HoldCapture(asked.ID)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := w.core.resume(w.ctx, asked.ID, resumedByServer)
		assert.NoError(t, err)
	}()
	<-reached
	require.Equal(t, capturing, w.attempt(asked.ID).Status)

	ready := gateway.Step{
		Status:         gateway.StatusCapturing,
		GatewayData:    json.RawMessage(`{"v":1}`),
		Authentication: &gateway.Authentication{Method: gateway.AuthenticationThreeDSecure, Status: ptr.To(gateway.AuthenticationAuthenticated)},
	}
	after, err := w.core.afterAuthentication(w.ctx, w.call(asked), ready, nil)
	require.NoError(t, err)
	require.Equal(t, capturing, after.Status)

	release()
	<-done
	require.Equal(t, 1, w.fake.Captures(asked.ID), "an answer to an older version that changes nothing never sends PAY again")
	require.Equal(t, succeeded, w.attempt(asked.ID).Status)
}

func TestAnAnswerThatSaysNothingNewWritesNothing(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeOpenOnceThenApprove)

	still, err := w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(t, err)
	require.Equal(t, requiresAction, still.Status)
	require.Equal(t, a.Version, w.attempt(a.ID).Version, "still at the bank changes nothing, so the browser's answer to this version still counts")
	require.True(t, a.UpdatedAt.Equal(w.attempt(a.ID).UpdatedAt))
}

func TestTwoTabsOneAttemptWins(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()

	var wg sync.WaitGroup
	results := make(chan error, 8)
	winners := make(chan store.PaymentAttempt, 8)
	for range 8 {
		wg.Go(func() {
			a, err := w.insert(intent.ID)
			if err == nil {
				winners <- a
			}
			results <- err
		})
	}
	wg.Wait()
	close(results)
	close(winners)

	require.Len(t, winners, 1)
	winner := <-winners
	for err := range results {
		if err == nil {
			continue
		}
		var active *ActiveAttemptError
		require.ErrorAs(t, err, &active)
		require.ErrorIs(t, err, ErrConflict)
		require.Equal(t, winner.ID, active.Attempt.ID)
	}
}

func (w *world) newAttempt(intentID uuid.UUID) newAttempt {
	return newAttempt{
		IntentID:       intentID,
		GatewayID:      w.gateway.ID,
		Method:         store.PaymentMethodTypeCard,
		PayerIP:        netip.MustParseAddr("212.26.0.1"),
		PayerUserAgent: "test",
		IdempotencyKey: uuid.NewString(),
		RequestHash:    make([]byte, 32),
	}
}

func TestTakeOverIsOneStep(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	first := w.started(intent.ID, gatewaytest.ChallengeThenApprove)

	second, err := w.core.takeOver(w.ctx, first.ID, w.newAttempt(intent.ID))
	require.NoError(t, err)

	ended := w.attempt(first.ID)
	require.Equal(t, canceled, ended.Status)
	require.Equal(t, store.PaymentAttemptCancellationReasonCustomerCanceled, ptr.Deref(ended.CancellationReason))
	require.Nil(t, ended.NextAction)
	require.Equal(t, created, second.Status)
	require.Equal(t, store.PaymentIntentStatusProcessing, w.intent(intent.ID).Status)
	w.fake.Will(second.ID, gatewaytest.Approve)
	paid, err := w.core.start(w.ctx, second.ID, gateway.StartInput{})
	require.NoError(t, err)
	require.Equal(t, succeeded, paid.Status)
	require.Equal(t, 0, w.fake.Charges(first.ID))
}

func TestTakeOverKeepsTheOtherTabWhenItCannotInsert(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	for range maxAttemptsPerIntent - 1 {
		w.pay(intent.ID, gatewaytest.Decline)
	}
	last := w.started(intent.ID, gatewaytest.ChallengeThenApprove)

	_, err := w.core.takeOver(w.ctx, last.ID, w.newAttempt(intent.ID))
	require.ErrorIs(t, err, ErrRateLimited)

	require.Equal(t, requiresAction, w.attempt(last.ID).Status)
}

func TestTakeOverNeverStopsACapture(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.TimeoutAfterCharging)

	_, err := w.core.takeOver(w.ctx, a.ID, w.newAttempt(intent.ID))
	var active *ActiveAttemptError
	require.ErrorAs(t, err, &active)
	require.Equal(t, capturing, w.attempt(a.ID).Status)
}

func TestCustomerCancelReopensTheIntent(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.PendingThenApprove)
	require.Equal(t, processing, a.Status)

	a, err := w.core.cancelAttempt(w.ctx, a.ID)
	require.NoError(t, err)

	require.Equal(t, canceled, a.Status)
	require.Equal(t, store.PaymentIntentStatusRequiresPaymentMethod, w.intent(intent.ID).Status)
}

func TestCrashDuringPayIsReconciled(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()

	a := w.pay(intent.ID, gatewaytest.TimeoutAfterCharging)
	require.Equal(t, capturing, a.Status)
	require.Equal(t, store.PaymentIntentStatusProcessing, w.intent(intent.ID).Status)

	_, err := w.insert(intent.ID)
	require.ErrorIs(t, err, ErrConflict)

	a, err = w.core.reconcile(w.ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, succeeded, a.Status)
	require.Equal(t, 1, w.fake.Charges(a.ID))
	require.Equal(t, store.PaymentIntentStatusSucceeded, w.intent(intent.ID).Status)
}

func TestNeverSentFailsAtOnce(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()

	a := w.pay(intent.ID, gatewaytest.CrashBeforeSending)

	require.Equal(t, failed, a.Status)
	require.Equal(t, "processing_error", *a.FailureCode)
	require.Equal(t, 0, w.fake.Charges(a.ID))
	require.Equal(t, succeeded, w.pay(intent.ID, gatewaytest.Approve).Status)
}

func TestChargeFoundLate(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.NotFoundThenApprove)
	require.Equal(t, capturing, a.Status)

	a, err := w.core.reconcile(w.ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, capturing, a.Status)

	a, err = w.core.reconcile(w.ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, succeeded, a.Status)
}

func TestNotFoundBecomesFinalAfterTenMinutes(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.NeverAnswers)
	require.Equal(t, capturing, a.Status)

	w.exec("UPDATE payment_attempts SET capturing_at = $2 WHERE id = $1", a.ID, w.now().Add(-9*time.Minute))
	a, err := w.core.reconcile(w.ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, capturing, a.Status)

	w.exec("UPDATE payment_attempts SET capturing_at = $2 WHERE id = $1", a.ID, w.now().Add(-11*time.Minute))
	a, err = w.core.reconcile(w.ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, failed, a.Status)
	require.Equal(t, "processing_error", *a.FailureCode)
	require.Equal(t, store.PaymentIntentStatusRequiresPaymentMethod, w.intent(intent.ID).Status)
}

func TestCancelDuringCaptureIsRefused(t *testing.T) {
	w := newWorld(t)
	intent, session := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	reached, release := w.fake.HoldCapture(a.ID)

	done := make(chan error, 1)
	go func() {
		_, err := w.core.resume(w.ctx, a.ID, resumedByServer)
		done <- err
	}()
	<-reached
	var active *ActiveAttemptError
	require.ErrorAs(t, w.core.cancelSession(w.ctx, session.ID), &active)
	require.Equal(t, capturing, active.Attempt.Status)
	release()
	require.NoError(t, <-done)

	require.Equal(t, succeeded, w.attempt(a.ID).Status)
	require.Equal(t, 1, w.fake.Charges(a.ID))
	require.Equal(t, store.CheckoutSessionStatusComplete, w.session(session.ID).Status)
}

func TestCancelBeforeCaptureMeansNoCharge(t *testing.T) {
	w := newWorld(t)
	intent, session := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)

	require.NoError(t, w.core.cancelSession(w.ctx, session.ID))
	a, err := w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(t, err)

	require.Equal(t, canceled, a.Status)
	require.Equal(t, 0, w.fake.Charges(a.ID))
	require.Equal(t, store.PaymentIntentStatusCanceled, w.intent(intent.ID).Status)
}

func TestCustomerLeavingDuringCaptureStillSettles(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	reached, release := w.fake.HoldCapture(a.ID)
	ctx, cancel := context.WithCancel(w.ctx)

	done := make(chan error, 1)
	go func() {
		_, err := w.core.resume(ctx, a.ID, resumedByServer)
		done <- err
	}()
	<-reached
	cancel()
	release()
	require.NoError(t, <-done)

	require.Equal(t, succeeded, w.attempt(a.ID).Status)
	require.Equal(t, 1, w.fake.Charges(a.ID))
}

func TestNothingCancelsACapture(t *testing.T) {
	w := newWorld(t)
	intent, session := w.checkout()
	a := w.pay(intent.ID, gatewaytest.TimeoutAfterCharging)

	err := w.core.cancelSession(w.ctx, session.ID)
	var active *ActiveAttemptError
	require.ErrorAs(t, err, &active)
	_, err = w.core.cancelAttempt(w.ctx, a.ID)
	require.ErrorIs(t, err, ErrConflict)
	w.exec("UPDATE checkout_sessions SET expires_at = $2 WHERE id = $1", session.ID, w.now().Add(-time.Minute))
	require.NoError(t, w.core.expireSession(w.ctx, session.ID))

	require.Equal(t, capturing, w.attempt(a.ID).Status)
	require.Equal(t, store.CheckoutSessionStatusOpen, w.session(session.ID).Status)
	require.Equal(t, store.PaymentIntentStatusProcessing, w.intent(intent.ID).Status)
}

func TestPaidIntentCannotBeCanceled(t *testing.T) {
	w := newWorld(t)
	intent, session := w.checkout()
	w.pay(intent.ID, gatewaytest.Approve)

	require.ErrorIs(t, w.core.cancelSession(w.ctx, session.ID), ErrConflict)
	require.Equal(t, store.PaymentIntentStatusSucceeded, w.intent(intent.ID).Status)
}

func TestSessionIntentIsCanceledThroughItsSession(t *testing.T) {
	w := newWorld(t)
	intent, session := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)

	require.ErrorIs(t, w.core.cancelIntent(w.ctx, intent.ID), ErrConflict)
	require.NoError(t, w.core.cancelSession(w.ctx, session.ID))
	require.NoError(t, w.core.cancelSession(w.ctx, session.ID))

	ended := w.attempt(a.ID)
	require.Equal(t, canceled, ended.Status)
	require.Equal(t, store.PaymentAttemptCancellationReasonMerchantCanceled, ptr.Deref(ended.CancellationReason))
	i := w.intent(intent.ID)
	require.Equal(t, store.PaymentIntentStatusCanceled, i.Status)
	require.Equal(t, store.PaymentIntentCancellationReasonMerchantCanceled, ptr.Deref(i.CancellationReason))
	require.NotNil(t, w.session(session.ID).CanceledAt)
	_, err := w.insert(intent.ID)
	require.ErrorIs(t, err, ErrConflict)
}

func TestStandaloneIntentIsCanceledDirectly(t *testing.T) {
	w := newWorld(t)
	intent := w.seed.PaymentIntent(w.account.ID, store.EnvironmentTest)
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)

	require.NoError(t, w.core.cancelIntent(w.ctx, intent.ID))

	require.Equal(t, canceled, w.attempt(a.ID).Status)
	require.Equal(t, store.PaymentIntentStatusCanceled, w.intent(intent.ID).Status)
}

func TestExpiredSessionEndsEverything(t *testing.T) {
	w := newWorld(t)
	intent, session := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)

	require.NoError(t, w.core.expireSession(w.ctx, session.ID))
	require.Equal(t, store.CheckoutSessionStatusOpen, w.session(session.ID).Status)

	w.exec("UPDATE checkout_sessions SET expires_at = $2 WHERE id = $1", session.ID, w.now().Add(-time.Minute))
	require.NoError(t, w.core.expireSession(w.ctx, session.ID))

	require.Equal(t, store.CheckoutSessionStatusExpired, w.session(session.ID).Status)
	require.Equal(t, expired, w.attempt(a.ID).Status)
	i := w.intent(intent.ID)
	require.Equal(t, store.PaymentIntentStatusCanceled, i.Status)
	require.Equal(t, store.PaymentIntentCancellationReasonExpired, ptr.Deref(i.CancellationReason))
}

func TestExpiredAttemptIsNeverCharged(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)

	require.NoError(t, w.core.expireAttempt(w.ctx, a.ID))
	require.Equal(t, requiresAction, w.attempt(a.ID).Status)

	w.exec("UPDATE payment_attempts SET expires_at = $2 WHERE id = $1", a.ID, w.now().Add(-time.Second))
	a, err := w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(t, err)

	require.Equal(t, expired, a.Status)
	require.Equal(t, 0, w.fake.Charges(a.ID))
	require.Equal(t, store.PaymentIntentStatusRequiresPaymentMethod, w.intent(intent.ID).Status)
}

func TestExpiryJobEndsAnOpenAttempt(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	w.exec("UPDATE payment_attempts SET expires_at = $2 WHERE id = $1", a.ID, w.now().Add(-time.Second))

	require.NoError(t, w.core.expireAttempt(w.ctx, a.ID))

	require.Equal(t, expired, w.attempt(a.ID).Status)
	require.Nil(t, w.attempt(a.ID).NextAction)
}

func TestAttemptExpiresWithItsSession(t *testing.T) {
	w := newWorld(t)
	intent, session := w.checkout()
	soon := w.now().Add(5 * time.Minute)
	w.exec("UPDATE checkout_sessions SET expires_at = $2 WHERE id = $1", session.ID, soon)

	a, err := w.insert(intent.ID)
	require.NoError(t, err)

	require.WithinDuration(t, soon, a.ExpiresAt, time.Millisecond)
}

func TestStuckAttemptFails(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a, err := w.insert(intent.ID)
	require.NoError(t, err)

	w.exec("UPDATE payment_attempts SET created_at = $2 WHERE id = $1", a.ID, w.now().Add(-time.Minute))
	require.NoError(t, w.core.failStuck(w.ctx, a.ID))
	require.Equal(t, created, w.attempt(a.ID).Status)

	w.exec("UPDATE payment_attempts SET created_at = $2 WHERE id = $1", a.ID, w.now().Add(-3*time.Minute))
	require.NoError(t, w.core.failStuck(w.ctx, a.ID))
	stuck := w.attempt(a.ID)
	require.Equal(t, failed, stuck.Status)
	require.Equal(t, "processing_error", *stuck.FailureCode)
}

func TestLateAnswerIsIgnored(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a, err := w.insert(intent.ID)
	require.NoError(t, err)
	_, err = w.core.cancelAttempt(w.ctx, a.ID)
	require.NoError(t, err)

	a, err = w.core.afterAuthentication(w.ctx, w.call(a), readyStep(), nil)
	require.NoError(t, err)

	require.Equal(t, canceled, a.Status)
	require.Equal(t, 0, w.fake.Charges(a.ID))
}

func TestBadAuthenticationStepFailsBeforeMoney(t *testing.T) {
	steps := map[string]gateway.Step{
		"invalid step":                     {Status: gateway.StatusRequiresAction},
		"ready without saying how it knew": {Status: gateway.StatusCapturing},
	}
	for name, step := range steps {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			intent, _ := w.checkout()
			a, err := w.insert(intent.ID)
			require.NoError(t, err)

			a, err = w.core.afterAuthentication(w.ctx, w.call(a), step, nil)
			require.NoError(t, err)

			require.Equal(t, failed, a.Status)
			require.Equal(t, "processing_error", *a.FailureCode)
			require.Equal(t, 0, w.fake.Charges(a.ID))
		})
	}
}

func TestGatewayErrorBeforeCaptureFails(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a, err := w.insert(intent.ID)
	require.NoError(t, err)

	started := w.call(a)
	started.start = true
	a, err = w.core.afterAuthentication(w.ctx, started, gateway.Step{}, errors.New("connection reset"))
	require.NoError(t, err)

	require.Equal(t, failed, a.Status)
	require.Equal(t, "processing_error", *a.FailureCode)
}

func TestUnreadableCaptureAnswerStaysCapturing(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.TimeoutAfterCharging)

	for _, step := range []gateway.Step{
		{Status: gateway.StatusFailed},
		{Status: gateway.StatusRequiresAction, NextAction: &gateway.NextAction{Redirect: &gateway.Redirect{URL: "https://acs.test"}}},
		{Status: gateway.StatusCapturing},
	} {
		settled, err := w.core.settle(w.ctx, a.ID, step)
		require.NoError(t, err)
		require.Equal(t, capturing, settled.Status)
	}
}

func TestTenAttemptsPerIntent(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	for range maxAttemptsPerIntent {
		require.Equal(t, failed, w.pay(intent.ID, gatewaytest.Decline).Status)
	}

	_, err := w.insert(intent.ID)
	require.ErrorIs(t, err, ErrRateLimited)
}

func TestClosedSessionTakesNoAttempt(t *testing.T) {
	w := newWorld(t)
	intent, session := w.checkout()
	w.exec("UPDATE checkout_sessions SET expires_at = $2 WHERE id = $1", session.ID, w.now().Add(-time.Second))

	_, err := w.insert(intent.ID)
	require.ErrorIs(t, err, ErrConflict)
}

func TestUnknownIdsAreNotFound(t *testing.T) {
	w := newWorld(t)

	_, err := w.insert(uuid.New())
	require.ErrorIs(t, err, ErrNotFound)
	_, err = w.core.resume(w.ctx, uuid.New(), resumedByServer)
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorIs(t, w.core.cancelSession(w.ctx, uuid.New()), ErrNotFound)
}

func TestOnlyTheMoveIntoCapturingCharges(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.TimeoutAfterCharging)
	require.Equal(t, capturing, a.Status)
	require.Equal(t, 1, w.fake.Charges(a.ID))

	again, err := w.core.afterAuthentication(w.ctx, w.call(a), readyStep(), nil)
	require.NoError(t, err)

	require.Equal(t, capturing, again.Status)
	require.Equal(t, 1, w.fake.Captures(a.ID), "the second ready step sends no second capture")
}

func TestConcurrentAttemptsWithoutASession(t *testing.T) {
	w := newWorld(t)
	intent := w.seed.PaymentIntent(w.account.ID, store.EnvironmentTest)
	gate, err := w.db.Pool.Begin(w.ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = gate.Rollback(w.ctx) })
	_, err = gate.Exec(w.ctx, "LOCK TABLE payment_attempts IN SHARE MODE")
	require.NoError(t, err)
	callers := int(w.db.Pool.Config().MaxConns) - 2
	require.GreaterOrEqual(t, callers, 2)
	warm := make([]*pgxpool.Conn, 0, callers)
	for range callers {
		conn, err := w.db.Pool.Acquire(w.ctx)
		require.NoError(t, err)
		warm = append(warm, conn)
	}
	for _, conn := range warm {
		conn.Release()
	}

	var wg sync.WaitGroup
	results := make(chan error, callers)
	for range callers {
		wg.Go(func() {
			_, err := w.insert(intent.ID)
			results <- err
		})
	}
	require.Eventually(t, func() bool {
		var waiting int
		err := w.db.Pool.QueryRow(w.ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%payment_%'").Scan(&waiting)
		return err == nil && waiting >= callers
	}, 5*time.Second, 10*time.Millisecond, "every caller should queue behind the lock")
	require.NoError(t, gate.Rollback(w.ctx))
	wg.Wait()
	close(results)

	won := 0
	for err := range results {
		if err == nil {
			won++
			continue
		}
		var active *ActiveAttemptError
		require.ErrorAs(t, err, &active)
	}
	require.Equal(t, 1, won)
}

func TestWriteRefusesImpossibleMoves(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.TimeoutAfterCharging)

	moves := map[string]func(store.PaymentAttempt) attemptChange{
		"capturing to canceled": func(a store.PaymentAttempt) attemptChange {
			return cancellation(a, store.PaymentAttemptCancellationReasonCustomerCanceled)
		},
		"capturing to expired": expiry,
		"rewriting a capture":  changeOf,
	}
	for name, move := range moves {
		t.Run(name, func(t *testing.T) {
			err := w.core.inAttempt(w.ctx, a.ID, func(l *locked, current store.PaymentAttempt) error {
				_, err := l.write(w.ctx, move(current))
				return err
			})
			require.ErrorIs(t, err, errImpossibleMove)
			require.Equal(t, capturing, w.attempt(a.ID).Status)
		})
	}
}

func TestAChangeBuiltFromAnOldRowIsRefused(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a, err := w.insert(intent.ID)
	require.NoError(t, err)

	cases := map[string]func(current store.PaymentAttempt) attemptChange{
		"an empty change": func(store.PaymentAttempt) attemptChange { return attemptChange{} },
		"a row read before the last write": func(current store.PaymentAttempt) attemptChange {
			old := current
			old.Version--
			return expiry(old)
		},
		"a change pointed at another row": func(current store.PaymentAttempt) attemptChange {
			c := expiry(current)
			c.next.ID = uuid.New()
			return c
		},
	}
	w.exec("UPDATE payment_attempts SET version = version + 1 WHERE id = $1", a.ID)
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			err := w.core.inAttempt(w.ctx, a.ID, func(l *locked, current store.PaymentAttempt) error {
				_, err := l.write(w.ctx, change(current))
				return err
			})
			require.Error(t, err)
			require.Equal(t, created, w.attempt(a.ID).Status)
		})
	}
}

func TestAChangeKeepsEveryColumnItDoesNotSet(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a, err := w.insert(intent.ID)
	require.NoError(t, err)
	w.exec(`UPDATE payment_attempts SET status = 'requires_action', gateway_data = '{"v":7}', next_action = '{"type":"redirect"}',
		payment_method_details = '{"brand":"visa"}', authentication_method = 'three_d_secure', authentication_status = 'attempted',
		eci = '05', liability_shift = true, gateway_failure_code = 'SOFT' WHERE id = $1`, a.ID)
	before := w.attempt(a.ID)

	var after store.PaymentAttempt
	err = w.core.inAttempt(w.ctx, a.ID, func(l *locked, current store.PaymentAttempt) error {
		after, err = l.write(w.ctx, cancellation(current, store.PaymentAttemptCancellationReasonCustomerCanceled))
		return err
	})
	require.NoError(t, err)

	require.Equal(t, canceled, after.Status)
	require.Nil(t, after.NextAction, "a canceled attempt asks nothing more of the customer")
	require.JSONEq(t, string(before.GatewayData), string(after.GatewayData))
	require.JSONEq(t, string(before.PaymentMethodDetails), string(after.PaymentMethodDetails))
	require.Equal(t, before.AuthenticationMethod, after.AuthenticationMethod)
	require.Equal(t, before.AuthenticationStatus, after.AuthenticationStatus)
	require.Equal(t, before.ECI, after.ECI)
	require.Equal(t, before.LiabilityShift, after.LiabilityShift)
	require.Equal(t, before.GatewayFailureCode, after.GatewayFailureCode)
	require.Equal(t, before.StartedAt, after.StartedAt)
	require.Equal(t, before.Version+1, after.Version)
}

func readyStep() gateway.Step {
	return gateway.Step{
		Status:         gateway.StatusCapturing,
		GatewayData:    json.RawMessage(`{"v":1}`),
		Authentication: &gateway.Authentication{Method: gateway.AuthenticationThreeDSecure},
	}
}

func logged(ctx context.Context) (context.Context, *bytes.Buffer) {
	var buf bytes.Buffer
	return zerolog.New(&buf).WithContext(ctx), &buf
}

func TestPendingAuthenticationThenApprove(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()

	a := w.started(intent.ID, gatewaytest.PendingThenApprove)
	require.Equal(t, processing, a.Status)
	require.Equal(t, store.PaymentIntentStatusProcessing, w.intent(intent.ID).Status)

	a, err := w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(t, err)
	require.Equal(t, succeeded, a.Status)
	require.Equal(t, 1, w.fake.Charges(a.ID))
}

func TestPendingAuthenticationThenChallenge(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.PendingThenChallenge)

	a, err := w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(t, err)
	require.Equal(t, requiresAction, a.Status)
	require.NotNil(t, a.NextAction)

	a, err = w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(t, err)
	require.Equal(t, succeeded, a.Status)
}

func TestStartReachesTheGatewayOnce(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a, err := w.insert(intent.ID)
	require.NoError(t, err)
	w.fake.Will(a.ID, gatewaytest.ChallengeThenApprove)
	reached, release := w.fake.HoldStart(a.ID)

	first := make(chan error, 1)
	go func() {
		_, err := w.core.start(w.ctx, a.ID, gateway.StartInput{})
		first <- err
	}()
	<-reached
	for range 5 {
		again, err := w.core.start(w.ctx, a.ID, gateway.StartInput{})
		require.NoError(t, err)
		require.Equal(t, created, again.Status)
	}
	release()
	require.NoError(t, <-first)

	started := w.attempt(a.ID)
	require.Equal(t, 1, w.fake.Starts(a.ID))
	require.Equal(t, requiresAction, started.Status)
	require.NotNil(t, started.StartedAt)
}

func TestStaleAnswerNeverOverwrites(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.PendingThenChallenge)
	asked := a

	moved, err := w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(t, err)
	require.Equal(t, requiresAction, moved.Status)

	stale := gateway.Step{Status: gateway.StatusProcessing, GatewayData: json.RawMessage(`{"v":1}`)}
	after, err := w.core.afterAuthentication(w.ctx, w.call(asked), stale, nil)
	require.NoError(t, err)

	require.Equal(t, requiresAction, after.Status)
	require.Equal(t, moved.NextAction, w.attempt(a.ID).NextAction)
}

func TestPaidBeforeCaptureIsLeftForReconcile(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a, err := w.insert(intent.ID)
	require.NoError(t, err)
	ctx, logs := logged(w.ctx)

	paid := gateway.Step{Status: gateway.StatusSucceeded, GatewayData: json.RawMessage(`{"v":1}`)}
	a, err = w.core.afterAuthentication(ctx, w.call(a), paid, nil)
	require.NoError(t, err)

	require.Equal(t, capturing, a.Status)
	require.NotNil(t, a.CapturingAt)
	require.Zero(t, w.fake.Captures(a.ID), "a payment the gateway already made is never captured again")
	require.Contains(t, logs.String(), `"alert":"paid_before_capture"`)
	require.Contains(t, logs.String(), publicid.Encode(publicid.Intent, intent.ID))
	require.Nil(t, a.CaptureSentAt)

	w.exec("UPDATE payment_attempts SET capturing_at = $2 WHERE id = $1", a.ID, w.now().Add(-11*time.Minute))
	a, err = w.core.reconcile(w.ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, capturing, a.Status)
	require.Equal(t, store.PaymentIntentStatusProcessing, w.intent(intent.ID).Status)
}

func TestChargeAfterFailureAlerts(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.NeverAnswers)
	w.exec("UPDATE payment_attempts SET capturing_at = $2 WHERE id = $1", a.ID, w.now().Add(-11*time.Minute))
	a, err := w.core.reconcile(w.ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, failed, a.Status)
	ctx, logs := logged(w.ctx)

	late := gateway.Step{Status: gateway.StatusSucceeded, GatewayData: json.RawMessage(`{"v":1}`)}
	a, err = w.core.settle(ctx, a.ID, late)
	require.NoError(t, err)

	require.Equal(t, failed, a.Status)
	require.Contains(t, logs.String(), `"alert":"capture_after_end"`)
	require.Contains(t, logs.String(), publicid.Encode(publicid.Attempt, a.ID))
}

func TestReconcileFindsADecline(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.TimeoutThenDeclined)
	require.Equal(t, capturing, a.Status)
	w.exec("UPDATE payment_attempts SET capturing_at = $2 WHERE id = $1", a.ID, w.now().Add(-reconcileAfter))

	a, err := w.core.reconcile(w.ctx, a.ID)
	require.NoError(t, err)

	require.Equal(t, failed, a.Status)
	require.Equal(t, "card_declined", *a.FailureCode)
	require.Equal(t, 0, w.fake.Charges(a.ID))
}

func TestAPaymentReadWhileItIsBeingMadeIsNeverAFailure(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	slow := &slowCapture{Adapter: w.fake}
	read := false
	slow.during = func() {
		read = true
		require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.coreWith(slow)}, CheckAttemptArgs{AttemptID: a.ID}))
		require.Equal(t, capturing, w.attempt(a.ID).Status, "the bank is still deciding")
	}

	a, err := w.coreWith(slow).resume(w.ctx, a.ID, resumedByServer)

	require.NoError(t, err)
	require.True(t, read)
	require.Equal(t, succeeded, a.Status)
	require.Equal(t, store.PaymentIntentStatusSucceeded, w.intent(intent.ID).Status)
}

func TestAnUnclearAnswerFailsThePaymentOnlyAfterTenMinutes(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.NeverAnswers)
	unclear := &reconcileWorker{c: w.coreWith(statusUnclear{w.fake})}

	w.exec("UPDATE payment_attempts SET capturing_at = $2 WHERE id = $1", a.ID, w.now().Add(-9*time.Minute))
	require.NoError(t, work(t, w.ctx, unclear, ReconcileArgs{AttemptID: a.ID}))
	require.Equal(t, capturing, w.attempt(a.ID).Status)
	_, err := w.insert(intent.ID)
	require.Error(t, err, "no second payment while the first may still go through")

	w.exec("UPDATE payment_attempts SET capturing_at = $2 WHERE id = $1", a.ID, w.now().Add(-11*time.Minute))
	require.NoError(t, work(t, w.ctx, unclear, ReconcileArgs{AttemptID: a.ID}))
	ended := w.attempt(a.ID)
	require.Equal(t, failed, ended.Status)
	require.Equal(t, "processing_error", *ended.FailureCode)
}

func TestReconcileWhenTheGatewayIsDown(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.TimeoutAfterCharging)
	down := &core{db: w.db.Pool, queries: w.q, accounts: identity.NewAccounts(w.db.Pool), jobs: testutil.Jobs(t, w.db.Pool), gateways: resolver{adapter: statusDown{w.fake}}, secrets: testSecrets, events: testEvents{}}

	_, err := down.reconcile(w.ctx, a.ID)

	require.ErrorIs(t, err, ErrGateway)
	require.Equal(t, capturing, w.attempt(a.ID).Status)
}

func TestSettlingAnEndedAttemptChangesNothing(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.Approve)

	_, err := w.core.settleWithFailure(w.ctx, a.ID, gateway.ErrNotSent)
	require.NoError(t, err)
	w.exec("UPDATE payment_attempts SET capturing_at = $2 WHERE id = $1", a.ID, w.now().Add(-time.Hour))
	_, err = w.core.settleNoOutcome(w.ctx, a.ID, gateway.ErrTransactionNotFound)
	require.NoError(t, err)

	require.Equal(t, succeeded, w.attempt(a.ID).Status)
}

type brokenResolver struct{}

func (brokenResolver) ClientAssets(store.Gateway) (gateway.ClientAssets, error) {
	return gateway.ClientAssets{Origins: []string{"https://gateway.fidraq.test"}}, nil
}

func (brokenResolver) Adapter(context.Context, store.Gateway) (gateway.Adapter, error) {
	return nil, errors.New("cannot decrypt the gateway password")
}

func TestSettlingASuccessTwiceRaisesNoAlert(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.Approve)
	ctx, logs := logged(w.ctx)

	again, err := w.core.settle(ctx, a.ID, gateway.Step{Status: gateway.StatusSucceeded, GatewayData: json.RawMessage(`{"v":1}`)})
	require.NoError(t, err)

	require.Equal(t, succeeded, again.Status)
	require.NotContains(t, logs.String(), "alert")
}

func TestStalePaidAnswerForAnEndedAttemptAlerts(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a, err := w.insert(intent.ID)
	require.NoError(t, err)
	_, err = w.core.cancelAttempt(w.ctx, a.ID)
	require.NoError(t, err)
	ctx, logs := logged(w.ctx)

	paid := gateway.Step{Status: gateway.StatusSucceeded, GatewayData: json.RawMessage(`{"v":1}`)}
	after, err := w.core.afterAuthentication(ctx, w.call(a), paid, nil)
	require.NoError(t, err)

	require.Equal(t, canceled, after.Status)
	require.Contains(t, logs.String(), `"alert":"capture_after_end"`)
}

func TestAnswerToAnOlderVersionIsIgnored(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	asked := w.started(intent.ID, gatewaytest.PendingTwiceThenApprove)
	require.Equal(t, processing, asked.Status)

	w.exec("UPDATE payment_attempts SET version = version + 1 WHERE id = $1", asked.ID)
	require.Greater(t, w.attempt(asked.ID).Version, asked.Version)

	challenge := gateway.Step{
		Status:      gateway.StatusRequiresAction,
		GatewayData: json.RawMessage(`{"v":1}`),
		NextAction:  &gateway.NextAction{Redirect: &gateway.Redirect{URL: "https://acs.test/old"}},
	}
	after, err := w.core.afterAuthentication(w.ctx, w.call(asked), challenge, nil)
	require.NoError(t, err)

	require.Equal(t, processing, after.Status)
	require.Nil(t, w.attempt(asked.ID).NextAction)
}

func TestContinueWithoutAnAnswerKeepsTheAttemptOpen(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)

	after, err := w.core.afterAuthentication(w.ctx, w.call(a), gateway.Step{}, errors.New("timeout"))

	require.ErrorIs(t, err, ErrGateway)
	require.Equal(t, requiresAction, after.Status)
	require.Equal(t, requiresAction, w.attempt(a.ID).Status)
	paid, err := w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(t, err)
	require.Equal(t, succeeded, paid.Status)
}

func TestBrokenGatewaySetupFailsTheStartLoudly(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a, err := w.insert(intent.ID)
	require.NoError(t, err)
	broken := &core{db: w.db.Pool, queries: w.q, accounts: identity.NewAccounts(w.db.Pool), jobs: testutil.Jobs(t, w.db.Pool), gateways: brokenResolver{}, secrets: testSecrets, events: testEvents{}}

	after, err := broken.start(w.ctx, a.ID, gateway.StartInput{})

	require.ErrorIs(t, err, ErrGateway)
	require.Equal(t, failed, after.Status)
	require.Equal(t, "processing_error", *after.FailureCode)
}

func TestStalePaidAnswerForAnOpenAttemptAlerts(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	asked := w.started(intent.ID, gatewaytest.PendingTwiceThenApprove)
	_, err := w.core.resume(w.ctx, asked.ID, resumedByServer)
	require.NoError(t, err)
	ctx, logs := logged(w.ctx)

	paid := gateway.Step{Status: gateway.StatusSucceeded, GatewayData: json.RawMessage(`{"v":1}`)}
	after, err := w.core.afterAuthentication(ctx, w.call(asked), paid, nil)
	require.NoError(t, err)

	require.Equal(t, capturing, after.Status)
	require.Nil(t, after.CaptureSentAt)
	require.Zero(t, w.fake.Captures(asked.ID))
	require.Contains(t, logs.String(), `"alert":"paid_before_capture"`)
}

func TestPaidAnswerAfterExpiryIsNeverExpired(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	w.exec("UPDATE payment_attempts SET expires_at = $2 WHERE id = $1", a.ID, w.now().Add(-time.Second))
	ctx, logs := logged(w.ctx)

	paid := gateway.Step{Status: gateway.StatusSucceeded, GatewayData: json.RawMessage(`{"v":1}`)}
	after, err := w.core.afterAuthentication(ctx, w.call(a), paid, nil)
	require.NoError(t, err)

	require.Equal(t, capturing, after.Status)
	require.Nil(t, after.CaptureSentAt)
	require.Zero(t, w.fake.Captures(a.ID))
	require.Equal(t, store.PaymentIntentStatusProcessing, w.intent(intent.ID).Status)
	require.Contains(t, logs.String(), `"alert":"paid_before_capture"`)
}

func TestLatePaidAnswerDuringOurCaptureRaisesNoAlert(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	asked := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	reached, release := w.fake.HoldCapture(asked.ID)
	done := make(chan error, 1)
	go func() {
		_, err := w.core.resume(w.ctx, asked.ID, resumedByServer)
		done <- err
	}()
	select {
	case <-reached:
	case err := <-done:
		t.Fatalf("resume ended before reaching capture: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("resume never reached capture")
	}
	ctx, logs := logged(w.ctx)

	paid := gateway.Step{Status: gateway.StatusSucceeded, GatewayData: json.RawMessage(`{"v":1}`)}
	after, err := w.core.afterAuthentication(ctx, w.call(asked), paid, nil)
	release()
	require.NoError(t, err)
	require.NoError(t, <-done)

	require.Equal(t, capturing, after.Status)
	require.NotContains(t, logs.String(), "alert")
	require.Equal(t, succeeded, w.attempt(asked.ID).Status)
}

func TestPaidAnswerThatFailsValidationIsStillPaid(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	ctx, logs := logged(w.ctx)

	broken := gateway.Step{Status: gateway.StatusSucceeded, Failure: &gateway.Failure{Code: gateway.FailureCardDeclined}}
	require.Error(t, broken.Validate())
	after, err := w.core.afterAuthentication(ctx, w.call(a), broken, nil)
	require.NoError(t, err)

	require.Equal(t, capturing, after.Status)
	require.Nil(t, after.CaptureSentAt)
	require.Nil(t, after.FailureCode)
	require.Zero(t, w.fake.Captures(a.ID))
	require.Contains(t, logs.String(), `"alert":"paid_before_capture"`)
}

func TestExpiredAttemptIsNeverSentToTheGateway(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	fresh, err := w.insert(intent.ID)
	require.NoError(t, err)
	w.fake.Will(fresh.ID, gatewaytest.Approve)
	w.exec("UPDATE payment_attempts SET expires_at = $2 WHERE id = $1", fresh.ID, w.now().Add(-time.Second))

	started, err := w.core.start(w.ctx, fresh.ID, gateway.StartInput{})
	require.NoError(t, err)
	require.Equal(t, expired, started.Status)
	require.Zero(t, w.fake.Starts(fresh.ID))

	challenged := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	w.exec("UPDATE payment_attempts SET expires_at = $2 WHERE id = $1", challenged.ID, w.now().Add(-time.Second))
	resumed, err := w.core.resume(w.ctx, challenged.ID, resumedByServer)
	require.NoError(t, err)
	require.Equal(t, expired, resumed.Status)
	require.Zero(t, w.fake.Continues(challenged.ID))
}

func TestTheBankHearsTheDetailsTheShopGaveAndTheOnesTheCustomerTyped(t *testing.T) {
	w := newWorld(t)
	intent, cs := w.checkout()
	w.exec("UPDATE checkout_sessions SET customer_name = 'Saleh Al-Rundi', customer_email = 'abualbaqa.alrundi@example.com' WHERE id = $1", cs.ID)
	a, err := w.insert(intent.ID)
	require.NoError(t, err)
	w.exec("UPDATE payment_attempts SET customer_phone = '+966501234567' WHERE id = $1", a.ID)
	w.fake.Will(a.ID, gatewaytest.Approve)

	_, err = w.core.start(w.ctx, a.ID, gateway.StartInput{Token: "tok"})
	require.NoError(t, err)

	sent := w.fake.Sent(a.ID)
	require.NotEmpty(t, sent)
	require.Equal(t, gateway.Payer{Name: "Saleh Al-Rundi", Email: "abualbaqa.alrundi@example.com", Phone: "+966501234567"}, sent[0].Payer)
}
