package payments

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
)

type queuedJob struct {
	Args        json.RawMessage
	Queue       string
	ScheduledAt time.Time
}

func queued(t *testing.T, w *world, kind string) []queuedJob {
	t.Helper()
	rows, err := w.db.Pool.Query(w.ctx, "SELECT args, queue, scheduled_at FROM river.river_job WHERE kind = $1 ORDER BY scheduled_at, id", kind)
	require.NoError(t, err)
	defer rows.Close()
	var out []queuedJob
	for rows.Next() {
		var j queuedJob
		require.NoError(t, rows.Scan(&j.Args, &j.Queue, &j.ScheduledAt))
		out = append(out, j)
	}
	require.NoError(t, rows.Err())
	return out
}

func work[T river.JobArgs](t *testing.T, ctx context.Context, worker river.Worker[T], args T) error {
	t.Helper()
	return worker.Work(ctx, &river.Job[T]{JobRow: &rivertype.JobRow{Kind: args.Kind()}, Args: args})
}

type statusPaid struct{ gateway.Adapter }

func (statusPaid) Status(context.Context, gateway.Attempt) (gateway.Step, error) {
	return gateway.Step{Status: gateway.StatusSucceeded, GatewayData: json.RawMessage(`{"v":1}`)}, nil
}

func (w *world) coreWith(adapter gateway.Adapter) *core {
	return &core{db: w.db.Pool, queries: w.q, accounts: identity.NewAccounts(w.db.Pool), jobs: testutil.Jobs(w.t, w.db.Pool), gateways: resolver{adapter: adapter}, secrets: testSecrets}
}

func TestACaptureIsWatchedFromTheMomentItStarts(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()

	a := w.pay(intent.ID, gatewaytest.TimeoutAfterCharging)

	require.Equal(t, capturing, a.Status)
	watch := queued(t, w, WatchCaptureArgs{}.Kind())
	require.Len(t, watch, 1)
	require.JSONEq(t, `{"attempt_id":"`+a.ID.String()+`"}`, string(watch[0].Args))
	require.Equal(t, QueueDefault, watch[0].Queue)
	require.WithinDuration(t, a.CapturingAt.Add(time.Hour), watch[0].ScheduledAt, time.Second)
}

func TestAFailedCaptureIsReadAgainAfterAnHourAndThenADay(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.NeverAnswers)
	w.exec("UPDATE payment_attempts SET capturing_at = $2 WHERE id = $1", a.ID, w.now().Add(-11*time.Minute))
	require.Empty(t, queued(t, w, RecheckCaptureArgs{}.Kind()))

	a, err := w.core.reconcile(w.ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, failed, a.Status)

	checks := queued(t, w, RecheckCaptureArgs{}.Kind())
	require.Len(t, checks, 1)
	require.JSONEq(t, `{"attempt_id":"`+a.ID.String()+`","last":false}`, string(checks[0].Args))
	require.WithinDuration(t, a.UpdatedAt.Add(time.Hour), checks[0].ScheduledAt, time.Second)
	require.Equal(t, QueueGateway, checks[0].Queue)

	require.NoError(t, work(t, w.ctx, &recheckCapture{c: w.core}, RecheckCaptureArgs{AttemptID: a.ID}))
	checks = queued(t, w, RecheckCaptureArgs{}.Kind())
	require.Len(t, checks, 2)
	require.JSONEq(t, `{"attempt_id":"`+a.ID.String()+`","last":true}`, string(checks[1].Args))
	require.WithinDuration(t, a.UpdatedAt.Add(24*time.Hour), checks[1].ScheduledAt, time.Second)

	require.NoError(t, work(t, w.ctx, &recheckCapture{c: w.core}, RecheckCaptureArgs{AttemptID: a.ID, Last: true}))
	require.Len(t, queued(t, w, RecheckCaptureArgs{}.Kind()), 2, "the last check schedules nothing more")
}

func TestADeclinedCaptureIsReadAgainToo(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()

	a := w.pay(intent.ID, gatewaytest.Decline)

	require.Equal(t, failed, a.Status)
	require.Len(t, queued(t, w, RecheckCaptureArgs{}.Kind()), 1)
}

func TestACaptureThatNeverLeftIsNotReadAgain(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()

	a := w.pay(intent.ID, gatewaytest.CrashBeforeSending)

	require.Equal(t, failed, a.Status)
	require.Nil(t, a.CaptureSentAt)
	require.Empty(t, queued(t, w, RecheckCaptureArgs{}.Kind()))
}

func TestFailuresBeforeCaptureAreNeverReadAgain(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()

	a := w.pay(intent.ID, gatewaytest.ChallengeFails)

	require.Equal(t, failed, a.Status)
	require.Empty(t, queued(t, w, RecheckCaptureArgs{}.Kind()))
	require.Empty(t, queued(t, w, WatchCaptureArgs{}.Kind()))
}

func TestTheWatchAlertsOnlyWhileTheCaptureIsUnresolved(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.TimeoutAfterCharging)
	watch := &watchCapture{c: w.core}

	ctx, logs := logged(w.ctx)
	require.NoError(t, work(t, ctx, watch, WatchCaptureArgs{AttemptID: a.ID}))
	require.Contains(t, logs.String(), `"alert":"capture_unresolved"`)
	require.Contains(t, logs.String(), publicid.Encode(publicid.Attempt, a.ID))

	_, err := w.core.reconcile(w.ctx, a.ID)
	require.NoError(t, err)
	ctx, logs = logged(w.ctx)
	require.NoError(t, work(t, ctx, watch, WatchCaptureArgs{AttemptID: a.ID}))
	require.Empty(t, logs.String())

	require.NoError(t, work(t, ctx, watch, WatchCaptureArgs{AttemptID: uuid.New()}))
}

func TestARecheckAlertsWhenTheMoneyTurnsUpAndNeverChangesTheAttempt(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.Decline)
	args := RecheckCaptureArgs{AttemptID: a.ID}

	ctx, logs := logged(w.ctx)
	require.NoError(t, work(t, ctx, &recheckCapture{c: w.core}, RecheckCaptureArgs{AttemptID: a.ID, Last: true}))
	require.Empty(t, logs.String(), "a capture still declined is quiet")

	ctx, logs = logged(w.ctx)
	require.NoError(t, work(t, ctx, &recheckCapture{c: w.coreWith(statusPaid{w.fake})}, args))
	require.Contains(t, logs.String(), `"alert":"capture_after_end"`)
	require.Len(t, queued(t, w, RecheckCaptureArgs{}.Kind()), 1, "money that turned up alerts once and is not read again")

	after := w.attempt(a.ID)
	require.Equal(t, failed, after.Status)
	require.Equal(t, a.Version, after.Version)
	require.Equal(t, store.PaymentIntentStatusRequiresPaymentMethod, w.intent(intent.ID).Status)
}

func TestARecheckThatFindsNothingIsQuiet(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.NeverAnswers)
	w.exec("UPDATE payment_attempts SET capturing_at = $2 WHERE id = $1", a.ID, w.now().Add(-11*time.Minute))
	_, err := w.core.reconcile(w.ctx, a.ID)
	require.NoError(t, err)

	ctx, logs := logged(w.ctx)
	require.NoError(t, work(t, ctx, &recheckCapture{c: w.core}, RecheckCaptureArgs{AttemptID: a.ID, Last: true}))
	require.Empty(t, logs.String())
}

func TestARecheckRetriesWhenTheGatewayIsDown(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.Decline)

	err := work(t, w.ctx, &recheckCapture{c: w.coreWith(statusDown{w.fake})}, RecheckCaptureArgs{AttemptID: a.ID})

	require.Error(t, err)
}

func TestReconcileDueQueuesOnlyCapturesOlderThanAMinuteOnce(t *testing.T) {
	w := newWorld(t)
	oldIntent, _ := w.checkout()
	old := w.pay(oldIntent.ID, gatewaytest.TimeoutAfterCharging)
	w.exec("UPDATE payment_attempts SET capturing_at = $2 WHERE id = $1", old.ID, w.now().Add(-2*time.Minute))
	freshIntent, _ := w.checkout()
	w.pay(freshIntent.ID, gatewaytest.TimeoutAfterCharging)
	due := &reconcileDue{c: w.core}

	require.NoError(t, work(t, w.ctx, due, ReconcileDueArgs{}))
	require.NoError(t, work(t, w.ctx, due, ReconcileDueArgs{}))

	jobs := queued(t, w, ReconcileArgs{}.Kind())
	require.Len(t, jobs, 1, "a reconcile already waiting is not queued twice")
	require.JSONEq(t, `{"attempt_id":"`+old.ID.String()+`"}`, string(jobs[0].Args))
	require.Equal(t, QueueGateway, jobs[0].Queue)

	w.exec("UPDATE river.river_job SET state = 'completed', finalized_at = now() WHERE kind = $1", ReconcileArgs{}.Kind())
	require.NoError(t, work(t, w.ctx, due, ReconcileDueArgs{}))
	require.Len(t, queued(t, w, ReconcileArgs{}.Kind()), 2, "a reconcile that finished while the attempt still captures is queued again")
	w.exec("UPDATE river.river_job SET state = 'discarded', finalized_at = now() WHERE kind = $1", ReconcileArgs{}.Kind())
	require.NoError(t, work(t, w.ctx, due, ReconcileDueArgs{}))
	require.Len(t, queued(t, w, ReconcileArgs{}.Kind()), 3, "so is one that used up its tries")

	require.NoError(t, work(t, w.ctx, &reconcileWorker{c: w.core}, ReconcileArgs{AttemptID: old.ID}))
	require.Equal(t, succeeded, w.attempt(old.ID).Status)
	require.NoError(t, work(t, w.ctx, &reconcileWorker{c: w.core}, ReconcileArgs{AttemptID: uuid.New()}))
}

func TestReconcileRetriesWhenTheGatewayIsDown(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.TimeoutAfterCharging)

	err := work(t, w.ctx, &reconcileWorker{c: w.coreWith(statusDown{w.fake})}, ReconcileArgs{AttemptID: a.ID})

	require.ErrorIs(t, err, ErrGateway)
	require.Equal(t, capturing, w.attempt(a.ID).Status)
}

func TestExpiryDueQueuesEveryEndingAndEachJobEndsIt(t *testing.T) {
	w := newWorld(t)
	sessionIntent, session := w.checkout()
	w.exec("UPDATE checkout_sessions SET expires_at = $2 WHERE id = $1", session.ID, w.now().Add(-time.Minute))
	expiringIntent, _ := w.checkout()
	expiring := w.started(expiringIntent.ID, gatewaytest.ChallengeThenApprove)
	w.exec("UPDATE payment_attempts SET expires_at = $2 WHERE id = $1", expiring.ID, w.now().Add(-time.Minute))
	stuckIntent, _ := w.checkout()
	stuck, err := w.insert(stuckIntent.ID)
	require.NoError(t, err)
	w.exec("UPDATE payment_attempts SET created_at = $2 WHERE id = $1", stuck.ID, w.now().Add(-3*time.Minute))
	quietIntent, _ := w.checkout()
	w.started(quietIntent.ID, gatewaytest.ChallengeThenApprove)

	require.NoError(t, work(t, w.ctx, &expiryDue{c: w.core}, ExpiryDueArgs{}))
	require.NoError(t, work(t, w.ctx, &expiryDue{c: w.core}, ExpiryDueArgs{}))

	sessions := queued(t, w, ExpireSessionArgs{}.Kind())
	require.Len(t, sessions, 1)
	require.JSONEq(t, `{"session_id":"`+session.ID.String()+`"}`, string(sessions[0].Args))
	attempts := queued(t, w, ExpireAttemptArgs{}.Kind())
	require.Len(t, attempts, 1)
	require.JSONEq(t, `{"attempt_id":"`+expiring.ID.String()+`"}`, string(attempts[0].Args))
	stuckJobs := queued(t, w, FailStuckArgs{}.Kind())
	require.Len(t, stuckJobs, 1)
	require.JSONEq(t, `{"attempt_id":"`+stuck.ID.String()+`"}`, string(stuckJobs[0].Args))

	require.NoError(t, work(t, w.ctx, &expireSession{c: w.core}, ExpireSessionArgs{SessionID: session.ID}))
	require.NoError(t, work(t, w.ctx, &expireAttempt{c: w.core}, ExpireAttemptArgs{AttemptID: expiring.ID}))
	require.NoError(t, work(t, w.ctx, &failStuck{c: w.core}, FailStuckArgs{AttemptID: stuck.ID}))
	require.Equal(t, store.CheckoutSessionStatusExpired, w.session(session.ID).Status)
	require.Equal(t, store.PaymentIntentStatusCanceled, w.intent(sessionIntent.ID).Status)
	require.Equal(t, expired, w.attempt(expiring.ID).Status)
	require.Equal(t, failed, w.attempt(stuck.ID).Status)

	for name, err := range map[string]error{
		"session": work(t, w.ctx, &expireSession{c: w.core}, ExpireSessionArgs{SessionID: uuid.New()}),
		"attempt": work(t, w.ctx, &expireAttempt{c: w.core}, ExpireAttemptArgs{AttemptID: uuid.New()}),
		"stuck":   work(t, w.ctx, &failStuck{c: w.core}, FailStuckArgs{AttemptID: uuid.New()}),
	} {
		require.NoError(t, err, "a row gone before its job ran is done, %s", name)
	}
}

func TestTheRefreshRunsDailyAtAFixedHourWhateverTheDeploys(t *testing.T) {
	riyadh := time.FixedZone("Riyadh", 3*60*60)
	d := dailyAt{hour: refreshHourUTC}
	require.Equal(t, time.Date(2026, 12, 6, 3, 0, 0, 0, time.UTC), d.Next(time.Date(2026, 12, 6, 2, 59, 0, 0, time.UTC)))
	require.Equal(t, time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC), d.Next(time.Date(2026, 12, 6, 3, 0, 0, 0, time.UTC)))
	require.Equal(t, time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC), d.Next(time.Date(2026, 12, 6, 23, 30, 0, 0, riyadh)))
	require.Len(t, (&Jobs{}).Periodic(), 4)
	require.Equal(t, 4, (&Jobs{}).Queues(4)[QueueGateway].MaxWorkers)
}

func TestASweepPagesThroughEveryDueRow(t *testing.T) {
	w := newWorld(t)
	var want []string
	for range 5 {
		intent, _ := w.checkout()
		a, err := w.insert(intent.ID)
		require.NoError(t, err)
		w.exec("UPDATE payment_attempts SET created_at = $2 WHERE id = $1", a.ID, w.now().Add(-3*time.Minute))
		want = append(want, a.ID.String())
	}
	now := w.now()
	pages := 0

	err := sweep(w.ctx, w.core, "stuck attempts", 2, func(at time.Time, id uuid.UUID, size int32) ([]store.ListStuckPaymentAttemptsRow, error) {
		pages++
		return w.q.ListStuckPaymentAttempts(w.ctx, store.ListStuckPaymentAttemptsParams{CreatedBefore: now.Add(-stuckAfter), AfterAt: at, AfterID: id, PageSize: size})
	}, func(r store.ListStuckPaymentAttemptsRow) (time.Time, uuid.UUID, jobArgs) {
		return r.CreatedAt, r.ID, FailStuckArgs{AttemptID: r.ID}
	})

	require.NoError(t, err)
	require.Equal(t, 3, pages)
	var got []string
	for _, j := range queued(t, w, FailStuckArgs{}.Kind()) {
		var args FailStuckArgs
		require.NoError(t, json.Unmarshal(j.Args, &args))
		got = append(got, args.AttemptID.String())
	}
	require.ElementsMatch(t, want, got)
}

func TestAResumeJobFinishesAPaymentTheCustomerApprovedAfterClosingThePage(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	require.Equal(t, requiresAction, a.Status)

	require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, CheckAttemptArgs{AttemptID: a.ID}))
	require.Equal(t, succeeded, w.attempt(a.ID).Status, "the bank approved it while nobody was on the page")
	require.Equal(t, 1, w.fake.Captures(a.ID))

	require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, CheckAttemptArgs{AttemptID: a.ID}), "a late repeat finds the payment done")
	require.Equal(t, 1, w.fake.Captures(a.ID))
	require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, CheckAttemptArgs{AttemptID: uuid.New()}), "an attempt that is gone is nothing to do")
}

func TestAResumeJobFinishesAPaymentTheGatewayWasStillCheckingWhenThePageClosed(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.PendingThenApprove)
	require.Equal(t, processing, a.Status)

	require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, CheckAttemptArgs{AttemptID: a.ID}))
	require.Equal(t, succeeded, w.attempt(a.ID).Status)
}

func TestAnUpdateThatComesWhileTheCustomerIsStillAtTheBankIsFollowedByTheNextOne(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeOpenOnceThenApprove)

	require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, CheckAttemptArgs{AttemptID: a.ID}))
	require.Equal(t, requiresAction, w.attempt(a.ID).Status)
	require.Equal(t, a.Version, w.attempt(a.ID).Version)

	require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, CheckAttemptArgs{AttemptID: a.ID}))
	require.Equal(t, succeeded, w.attempt(a.ID).Status)
	require.Equal(t, 1, w.fake.Captures(a.ID))
}

func TestACheckOfAnEndedCaptureReadsItNowAndLeavesThePlannedRechecks(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.pay(intent.ID, gatewaytest.NeverAnswers)
	w.exec("UPDATE payment_attempts SET capturing_at = $2 WHERE id = $1", a.ID, w.now().Add(-11*time.Minute))
	a, err := w.core.reconcile(w.ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, failed, a.Status)
	planned := queued(t, w, RecheckCaptureArgs{}.Kind())
	require.Len(t, planned, 1)

	require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, CheckAttemptArgs{AttemptID: a.ID}))
	after := queued(t, w, RecheckCaptureArgs{}.Kind())
	require.Len(t, after, 1, "the planned rechecks stay as they were")
	require.Equal(t, planned[0], after[0])
}

func TestFidraqLooksAtAPaymentStillAtTheBankBeforeItExpires(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	a := w.started(intent.ID, gatewaytest.ChallengeThenApprove)
	later, _ := w.checkout()
	notYet := w.started(later.ID, gatewaytest.ChallengeThenApprove)
	w.exec("UPDATE payment_attempts SET expires_at = $2 WHERE id = $1", a.ID, w.now().Add(time.Minute))

	require.NoError(t, work(t, w.ctx, &expiryDue{c: w.core}, ExpiryDueArgs{}))
	checks := queued(t, w, CheckAttemptArgs{}.Kind())
	require.Len(t, checks, 1, "only the attempt about to expire is looked at")
	require.JSONEq(t, `{"attempt_id":"`+a.ID.String()+`"}`, string(checks[0].Args))

	require.NoError(t, work(t, w.ctx, &checkAttempt{c: w.core}, CheckAttemptArgs{AttemptID: a.ID}))
	require.Equal(t, succeeded, w.attempt(a.ID).Status, "the customer passed 3-D Secure and closed the page, with no gateway updates set up")
	require.Equal(t, requiresAction, w.attempt(notYet.ID).Status)
}

func TestTheHourlyJobForgetsOnlyExpiredIdempotencyKeys(t *testing.T) {
	w := newWorld(t)
	now := w.now()
	keep := func(key string, made time.Time) {
		require.NoError(t, w.q.CreateIdempotencyKey(w.ctx, store.CreateIdempotencyKeyParams{
			AccountID: w.account.ID, Environment: store.EnvironmentTest, Key: key, Operation: opCreateSession,
			RequestHash: make([]byte, 32), ResourceID: uuid.New(), CreatedAt: made, ExpiresAt: made.Add(KeyKept),
		}))
	}
	keep("order-1001", now.Add(-KeyKept-time.Minute))
	keep("order-1002", now.Add(-KeyKept+time.Minute))

	require.NoError(t, (&forgetKeys{c: w.core}).Work(w.ctx, &river.Job[ForgetKeysArgs]{}))

	_, err := w.q.FindIdempotencyKey(w.ctx, store.FindIdempotencyKeyParams{AccountID: w.account.ID, Environment: store.EnvironmentTest, Key: "order-1002", Now: now})
	require.NoError(t, err, "a key younger than 24 hours is kept")
	var left int
	require.NoError(t, w.db.Pool.QueryRow(w.ctx, "SELECT count(*) FROM idempotency_keys").Scan(&left))
	require.Equal(t, 1, left, "the key older than 24 hours is gone")
}
