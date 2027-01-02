package payments

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
)

const (
	QueueDefault = "payments_default"
	QueueGateway = "payments_gateway"

	sweepEvery      = time.Minute
	lastLook        = 2 * sweepEvery
	refreshHourUTC  = 3
	reconcileAfter  = time.Minute
	unresolvedAfter = time.Hour
	firstRecheck    = time.Hour
	lastRecheck     = 24 * time.Hour
	duePage         = 500
	gatewayAttempts = 5
)

type JobQueue interface {
	InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error)
	InsertMany(ctx context.Context, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error)
}

type jobArgs interface {
	river.JobArgs
	river.JobArgsWithInsertOpts
}

func whileOpen() river.UniqueOpts {
	return river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled,
	}}
}

type (
	ReconcileDueArgs struct{}
	ReconcileArgs    struct {
		AttemptID uuid.UUID `json:"attempt_id"`
	}
	CheckAttemptArgs struct {
		AttemptID   uuid.UUID `json:"attempt_id"`
		AfterReturn bool      `json:"after_return,omitempty"`
	}
	WatchCaptureArgs struct {
		AttemptID uuid.UUID `json:"attempt_id"`
	}
	RecheckCaptureArgs struct {
		AttemptID uuid.UUID `json:"attempt_id"`
		Last      bool      `json:"last"`
	}
	ExpiryDueArgs     struct{}
	ExpireSessionArgs struct {
		SessionID uuid.UUID `json:"session_id"`
	}
	ExpireAttemptArgs struct {
		AttemptID uuid.UUID `json:"attempt_id"`
	}
	FailStuckArgs struct {
		AttemptID uuid.UUID `json:"attempt_id"`
	}
	RefreshDueArgs     struct{}
	RefreshGatewayArgs struct {
		GatewayID uuid.UUID `json:"gateway_id"`
	}
	ForgetKeysArgs struct{}
)

func (ReconcileDueArgs) Kind() string   { return "payments.attempts_reconcile_due" }
func (ReconcileArgs) Kind() string      { return "payments.attempts_reconcile" }
func (CheckAttemptArgs) Kind() string   { return "payments.attempts_check" }
func (WatchCaptureArgs) Kind() string   { return "payments.attempts_watch_capture" }
func (RecheckCaptureArgs) Kind() string { return "payments.attempts_recheck_capture" }
func (ExpiryDueArgs) Kind() string      { return "payments.expiry_due" }
func (ExpireSessionArgs) Kind() string  { return "payments.sessions_expire" }
func (ExpireAttemptArgs) Kind() string  { return "payments.attempts_expire" }
func (FailStuckArgs) Kind() string      { return "payments.attempts_fail_stuck" }
func (RefreshDueArgs) Kind() string     { return "payments.gateways_refresh_due" }
func (RefreshGatewayArgs) Kind() string { return "payments.gateways_refresh" }
func (ForgetKeysArgs) Kind() string     { return "payments.idempotency_keys_forget" }

func (ReconcileDueArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: QueueDefault} }
func (ReconcileArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueGateway, MaxAttempts: gatewayAttempts, UniqueOpts: whileOpen()}
}
func (CheckAttemptArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueGateway, MaxAttempts: gatewayAttempts, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateScheduled,
	}}}
}
func (WatchCaptureArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, UniqueOpts: whileOpen()}
}
func (RecheckCaptureArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueGateway, MaxAttempts: gatewayAttempts, UniqueOpts: whileOpen()}
}
func (ExpiryDueArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: QueueDefault} }
func (ExpireSessionArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, UniqueOpts: whileOpen()}
}
func (ExpireAttemptArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, UniqueOpts: whileOpen()}
}
func (FailStuckArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, UniqueOpts: whileOpen()}
}
func (RefreshDueArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: QueueDefault} }
func (ForgetKeysArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: QueueDefault} }
func (RefreshGatewayArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueGateway, MaxAttempts: gatewayAttempts, UniqueOpts: whileOpen()}
}

type Jobs struct {
	c        *core
	gateways *Gateways
}

func (j *Jobs) Register(workers *river.Workers) error {
	for _, add := range []func() error{
		func() error { return river.AddWorkerSafely(workers, &reconcileDue{c: j.c}) },
		func() error { return river.AddWorkerSafely(workers, &reconcileWorker{c: j.c}) },
		func() error { return river.AddWorkerSafely(workers, &checkAttempt{c: j.c}) },
		func() error { return river.AddWorkerSafely(workers, &watchCapture{c: j.c}) },
		func() error { return river.AddWorkerSafely(workers, &recheckCapture{c: j.c}) },
		func() error { return river.AddWorkerSafely(workers, &expiryDue{c: j.c}) },
		func() error { return river.AddWorkerSafely(workers, &expireSession{c: j.c}) },
		func() error { return river.AddWorkerSafely(workers, &expireAttempt{c: j.c}) },
		func() error { return river.AddWorkerSafely(workers, &failStuck{c: j.c}) },
		func() error { return river.AddWorkerSafely(workers, &refreshDue{c: j.c}) },
		func() error { return river.AddWorkerSafely(workers, &refreshGateway{g: j.gateways}) },
		func() error { return river.AddWorkerSafely(workers, &forgetKeys{c: j.c}) },
	} {
		if err := add(); err != nil {
			return fmt.Errorf("register a payments job: %w", err)
		}
	}
	return nil
}

func (j *Jobs) Periodic() []*river.PeriodicJob {
	periodic := func(schedule river.PeriodicSchedule, args jobArgs, onStart bool) *river.PeriodicJob {
		return river.NewPeriodicJob(schedule, func() (river.JobArgs, *river.InsertOpts) {
			opts := args.InsertOpts()
			return args, &opts
		}, &river.PeriodicJobOpts{ID: args.Kind(), RunOnStart: onStart})
	}
	return []*river.PeriodicJob{
		periodic(river.PeriodicInterval(sweepEvery), ReconcileDueArgs{}, true),
		periodic(river.PeriodicInterval(sweepEvery), ExpiryDueArgs{}, true),
		periodic(dailyAt{hour: refreshHourUTC}, RefreshDueArgs{}, false),
		periodic(river.PeriodicInterval(time.Hour), ForgetKeysArgs{}, true),
	}
}

type dailyAt struct{ hour int }

func (d dailyAt) Next(current time.Time) time.Time {
	t := current.UTC()
	next := time.Date(t.Year(), t.Month(), t.Day(), d.hour, 0, 0, 0, time.UTC)
	if !next.After(t) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

func (j *Jobs) Queues(gatewayWorkers int) map[string]river.QueueConfig {
	return map[string]river.QueueConfig{
		QueueDefault: {MaxWorkers: 10},
		QueueGateway: {MaxWorkers: gatewayWorkers},
	}
}

func (c *core) queueAt(ctx context.Context, args jobArgs, at time.Time) error {
	opts := args.InsertOpts()
	opts.ScheduledAt = at
	if _, err := c.jobs.InsertMany(ctx, []river.InsertManyParams{{Args: args, InsertOpts: &opts}}); err != nil {
		return fmt.Errorf("schedule %s: %w", args.Kind(), err)
	}
	return nil
}

func (c *core) queueAll(ctx context.Context, args []jobArgs) error {
	if len(args) == 0 {
		return nil
	}
	params := make([]river.InsertManyParams, len(args))
	for i, a := range args {
		opts := a.InsertOpts()
		params[i] = river.InsertManyParams{Args: a, InsertOpts: &opts}
	}
	if _, err := c.jobs.InsertMany(ctx, params); err != nil {
		return fmt.Errorf("queue %d jobs: %w", len(args), err)
	}
	return nil
}

type reconcileDue struct {
	river.WorkerDefaults[ReconcileDueArgs]
	c *core
}

func (w *reconcileDue) Work(ctx context.Context, _ *river.Job[ReconcileDueArgs]) error {
	now, err := w.c.now(ctx)
	if err != nil {
		return err
	}
	return sweep(ctx, w.c, "attempts to reconcile", duePage, func(at time.Time, id uuid.UUID, size int32) ([]store.ListPaymentAttemptsToReconcileRow, error) {
		return w.c.queries.ListPaymentAttemptsToReconcile(ctx, store.ListPaymentAttemptsToReconcileParams{CapturedBefore: now.Add(-reconcileAfter), AfterAt: at, AfterID: id, PageSize: size})
	}, func(r store.ListPaymentAttemptsToReconcileRow) (time.Time, uuid.UUID, jobArgs) {
		return *r.CapturingAt, r.ID, ReconcileArgs{AttemptID: r.ID}
	})
}

func sweep[R any](ctx context.Context, c *core, what string, size int32, page func(afterAt time.Time, afterID uuid.UUID, size int32) ([]R, error), job func(R) (time.Time, uuid.UUID, jobArgs)) error {
	var afterAt time.Time
	var afterID uuid.UUID
	for {
		rows, err := page(afterAt, afterID, size)
		if err != nil {
			return fmt.Errorf("list %s: %w", what, err)
		}
		args := make([]jobArgs, len(rows))
		for i, r := range rows {
			afterAt, afterID, args[i] = job(r)
		}
		if err := c.queueAll(ctx, args); err != nil {
			return err
		}
		if len(rows) < int(size) {
			return nil
		}
	}
}

type reconcileWorker struct {
	river.WorkerDefaults[ReconcileArgs]
	c *core
}

func (w *reconcileWorker) Work(ctx context.Context, job *river.Job[ReconcileArgs]) error {
	_, err := w.c.reconcile(ctx, job.Args.AttemptID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func (c *core) recheck(ctx context.Context, a store.PaymentAttempt) (bool, error) {
	cl, err := c.prepareCall(ctx, a)
	if err != nil {
		return false, err
	}
	step, err := cl.adapter.Status(tagged(ctx, a), cl.input)
	if errors.Is(err, gateway.ErrTransactionNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the capture again: %w", err)
	}
	if _, err := c.settle(ctx, a.ID, step); err != nil {
		return false, err
	}
	return step.Status == gateway.StatusSucceeded, nil
}

type checkAttempt struct {
	river.WorkerDefaults[CheckAttemptArgs]
	c *core
}

func (w *checkAttempt) Work(ctx context.Context, job *river.Job[CheckAttemptArgs]) error {
	a, err := w.c.load(ctx, job.Args.AttemptID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case a.Status == requiresAction || a.Status == processing:
		_, err = w.c.resume(ctx, a.ID, resumedByServer)
		if waiting, ok := errors.AsType[stillChecking](err); ok {
			return river.JobSnooze(waiting.left + deviceCheckGrace)
		}
	case a.Status == capturing:
		_, err = w.c.reconcile(ctx, a.ID)
	case isEnded(a.Status) && a.CaptureSentAt != nil:
		_, err = w.c.recheck(ctx, a)
	}
	return err
}

type watchCapture struct {
	river.WorkerDefaults[WatchCaptureArgs]
	c *core
}

func (w *watchCapture) Work(ctx context.Context, job *river.Job[WatchCaptureArgs]) error {
	a, err := w.c.load(ctx, job.Args.AttemptID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if a.Status == capturing {
		alerts.Raise(ctx, alerts.Alert{Kind: alerts.CaptureUnresolved, Message: "a capture is still unconfirmed after an hour; check it with the bank", Fields: attemptFields(a)})
	}
	return nil
}

type recheckCapture struct {
	river.WorkerDefaults[RecheckCaptureArgs]
	c *core
}

func (w *recheckCapture) Work(ctx context.Context, job *river.Job[RecheckCaptureArgs]) error {
	a, err := w.c.load(ctx, job.Args.AttemptID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	paid, err := w.c.recheck(ctx, a)
	if err != nil || paid {
		return err
	}
	if job.Args.Last {
		return nil
	}
	return w.c.queueAt(ctx, RecheckCaptureArgs{AttemptID: a.ID, Last: true}, a.UpdatedAt.Add(lastRecheck))
}

type expiryDue struct {
	river.WorkerDefaults[ExpiryDueArgs]
	c *core
}

func (w *expiryDue) Work(ctx context.Context, _ *river.Job[ExpiryDueArgs]) error {
	now, err := w.c.now(ctx)
	if err != nil {
		return err
	}
	if err := sweep(ctx, w.c, "sessions to expire", duePage, func(at time.Time, id uuid.UUID, size int32) ([]store.ListCheckoutSessionsToExpireRow, error) {
		return w.c.queries.ListCheckoutSessionsToExpire(ctx, store.ListCheckoutSessionsToExpireParams{Now: now, AfterAt: at, AfterID: id, PageSize: size})
	}, func(r store.ListCheckoutSessionsToExpireRow) (time.Time, uuid.UUID, jobArgs) {
		return r.ExpiresAt, r.ID, ExpireSessionArgs{SessionID: r.ID}
	}); err != nil {
		return err
	}
	if err := sweep(ctx, w.c, "attempts to expire", duePage, func(at time.Time, id uuid.UUID, size int32) ([]store.ListExpiredPaymentAttemptsRow, error) {
		return w.c.queries.ListExpiredPaymentAttempts(ctx, store.ListExpiredPaymentAttemptsParams{Now: now, AfterAt: at, AfterID: id, PageSize: size})
	}, func(r store.ListExpiredPaymentAttemptsRow) (time.Time, uuid.UUID, jobArgs) {
		return r.ExpiresAt, r.ID, ExpireAttemptArgs{AttemptID: r.ID}
	}); err != nil {
		return err
	}
	if err := sweep(ctx, w.c, "attempts to look at before they expire", duePage, func(at time.Time, id uuid.UUID, size int32) ([]store.ListPaymentAttemptsAboutToExpireRow, error) {
		return w.c.queries.ListPaymentAttemptsAboutToExpire(ctx, store.ListPaymentAttemptsAboutToExpireParams{Now: now, ExpiresBefore: now.Add(lastLook), AfterAt: at, AfterID: id, PageSize: size})
	}, func(r store.ListPaymentAttemptsAboutToExpireRow) (time.Time, uuid.UUID, jobArgs) {
		return r.ExpiresAt, r.ID, CheckAttemptArgs{AttemptID: r.ID}
	}); err != nil {
		return err
	}
	return sweep(ctx, w.c, "stuck attempts", duePage, func(at time.Time, id uuid.UUID, size int32) ([]store.ListStuckPaymentAttemptsRow, error) {
		return w.c.queries.ListStuckPaymentAttempts(ctx, store.ListStuckPaymentAttemptsParams{CreatedBefore: now.Add(-stuckAfter), AfterAt: at, AfterID: id, PageSize: size})
	}, func(r store.ListStuckPaymentAttemptsRow) (time.Time, uuid.UUID, jobArgs) {
		return r.CreatedAt, r.ID, FailStuckArgs{AttemptID: r.ID}
	})
}

type expireSession struct {
	river.WorkerDefaults[ExpireSessionArgs]
	c *core
}

func (w *expireSession) Work(ctx context.Context, job *river.Job[ExpireSessionArgs]) error {
	return ignoreGone(w.c.expireSession(ctx, job.Args.SessionID))
}

type expireAttempt struct {
	river.WorkerDefaults[ExpireAttemptArgs]
	c *core
}

func (w *expireAttempt) Work(ctx context.Context, job *river.Job[ExpireAttemptArgs]) error {
	return ignoreGone(w.c.expireAttempt(ctx, job.Args.AttemptID))
}

type failStuck struct {
	river.WorkerDefaults[FailStuckArgs]
	c *core
}

func (w *failStuck) Work(ctx context.Context, job *river.Job[FailStuckArgs]) error {
	return ignoreGone(w.c.failStuck(ctx, job.Args.AttemptID))
}

type refreshDue struct {
	river.WorkerDefaults[RefreshDueArgs]
	c *core
}

func (w *refreshDue) Work(ctx context.Context, _ *river.Job[RefreshDueArgs]) error {
	rows, err := w.c.queries.ListRoutedGateways(ctx)
	if err != nil {
		return fmt.Errorf("list gateways taking payments: %w", err)
	}
	args := make([]jobArgs, len(rows))
	for i, r := range rows {
		args[i] = RefreshGatewayArgs{GatewayID: r.ID}
	}
	return w.c.queueAll(ctx, args)
}

type forgetKeys struct {
	river.WorkerDefaults[ForgetKeysArgs]
	c *core
}

func (w *forgetKeys) Work(ctx context.Context, _ *river.Job[ForgetKeysArgs]) error {
	now, err := w.c.now(ctx)
	if err != nil {
		return err
	}
	n, err := w.c.queries.DeleteIdempotencyKeysExpiredBy(ctx, now)
	if err != nil {
		return fmt.Errorf("forget expired idempotency keys: %w", err)
	}
	log.Ctx(ctx).Info().Int64("keys", n).Msg("forgot expired idempotency keys")
	return nil
}

type refreshGateway struct {
	river.WorkerDefaults[RefreshGatewayArgs]
	g *Gateways
}

func (w *refreshGateway) Work(ctx context.Context, job *river.Job[RefreshGatewayArgs]) error {
	row, err := w.g.c.queries.GetGateway(ctx, job.Args.GatewayID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get gateway: %w", err)
	}
	if row.DeletedAt != nil {
		return nil
	}
	routes, err := w.g.c.routesOf(ctx, w.g.c.queries, row.ID)
	if err != nil {
		return err
	}
	if len(routes[row.ID]) == 0 {
		return nil
	}
	_, err = w.g.refresh(ctx, row)
	var failedCheck *VerificationError
	if errors.As(err, &failedCheck) || errors.Is(err, ErrConflict) {
		return nil
	}
	return ignoreGone(err)
}

func ignoreGone(err error) error {
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}
