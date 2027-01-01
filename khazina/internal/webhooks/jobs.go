package webhooks

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
)

const (
	Queue        = "webhooks"
	DisableAfter = 72 * time.Hour
	jobRetries   = 3
	noticeTries  = 10
	workers      = 20
)

func whileOpen() river.UniqueOpts {
	return river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled,
	}}
}

type DeliverArgs struct {
	DeliveryID uuid.UUID `json:"delivery_id"`
	Generation int32     `json:"generation"`
	Attempt    int       `json:"attempt"`
}

func (DeliverArgs) Kind() string { return "webhooks.deliver" }

func (DeliverArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: jobRetries, UniqueOpts: whileOpen()}
}

type NoticeArgs struct {
	EndpointID uuid.UUID `json:"endpoint_id"`
	To         string    `json:"to,omitempty"`
}

func (NoticeArgs) Kind() string { return "webhooks.endpoint_turned_off" }

func (NoticeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: noticeTries, UniqueOpts: whileOpen()}
}

type Secrets interface {
	Open(endpointID uuid.UUID, sealed []byte) (string, error)
}

type Notify interface {
	Recipients(ctx context.Context, endpoint store.WebhookEndpoint) ([]string, error)
	Send(ctx context.Context, endpoint store.WebhookEndpoint, to string) error
}

type JobQueue interface {
	InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error)
}

func Enqueue(ctx context.Context, jobs JobQueue, tx pgx.Tx, args river.JobArgs, opts river.InsertOpts) error {
	if _, err := jobs.InsertTx(ctx, tx, args, &opts); err != nil {
		return fmt.Errorf("queue %s: %w", args.Kind(), err)
	}
	return nil
}

type deliver struct {
	river.WorkerDefaults[DeliverArgs]
	db      *pgxpool.Pool
	jobs    JobQueue
	sender  *Sender
	secrets Secrets
}

func (w *deliver) Timeout(*river.Job[DeliverArgs]) time.Duration { return 2 * SendTimeout }

func (w *deliver) Work(ctx context.Context, job *river.Job[DeliverArgs]) error {
	err := w.send(ctx, job.Args)
	if err != nil && job.Attempt >= job.MaxAttempts {
		if endErr := w.finish(ctx, job.Args, gaveUp); endErr != nil {
			return errors.Join(err, endErr)
		}
	}
	return err
}

func (w *deliver) send(ctx context.Context, args DeliverArgs) error {
	q := store.New(w.db)
	row, err := q.GetDeliveryForSend(ctx, args.DeliveryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read delivery: %w", err)
	}
	if !current(row.WebhookDelivery, args.Generation) {
		return nil
	}
	if !row.WebhookEndpoint.Enabled {
		return w.finish(ctx, args, gaveUp)
	}
	secret, err := w.secrets.Open(row.WebhookEndpoint.ID, row.WebhookEndpoint.Secret)
	if err != nil {
		return fmt.Errorf("open the endpoint secret: %w", err)
	}
	now, err := q.Now(ctx)
	if err != nil {
		return fmt.Errorf("read database time: %w", err)
	}
	res := w.sender.Send(ctx, Target{URL: row.WebhookEndpoint.URL, Secret: secret}, Message{ID: EventID(row.Event.ID), Body: row.Event.Data}, now)
	return w.finish(ctx, args, func(tx pgx.Tx, q *store.Queries, endpoint store.WebhookEndpoint, d store.WebhookDelivery, now time.Time) (store.RecordDeliveryAttemptParams, bool, error) {
		return w.outcome(ctx, tx, q, endpoint, d, now, args, res)
	})
}

func gaveUp(pgx.Tx, *store.Queries, store.WebhookEndpoint, store.WebhookDelivery, time.Time) (store.RecordDeliveryAttemptParams, bool, error) {
	return store.RecordDeliveryAttemptParams{}, false, nil
}

func current(d store.WebhookDelivery, generation int32) bool {
	return d.Generation == generation && d.Status == store.WebhookDeliveryStatusPending
}

type decide func(tx pgx.Tx, q *store.Queries, endpoint store.WebhookEndpoint, d store.WebhookDelivery, now time.Time) (store.RecordDeliveryAttemptParams, bool, error)

func (w *deliver) finish(ctx context.Context, args DeliverArgs, next decide) error {
	tx, err := w.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx)
	q := store.New(tx)
	endpoint, d, ok, err := lock(ctx, q, args)
	if err != nil || !ok {
		return err
	}
	now, err := q.NowAfterLocking(ctx)
	if err != nil {
		return fmt.Errorf("read database time: %w", err)
	}
	p, attempted, err := next(tx, q, endpoint, d, now)
	if err != nil {
		return err
	}
	if !attempted {
		p = store.RecordDeliveryAttemptParams{ID: d.ID, Status: store.WebhookDeliveryStatusFailed, Attempts: d.Attempts, LastAttemptAt: d.LastAttemptAt, ResponseStatus: d.ResponseStatus, ResponseBody: d.ResponseBody, Error: d.Error}
	}
	if err := q.RecordDeliveryAttempt(ctx, p); err != nil {
		return fmt.Errorf("record attempt: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func lock(ctx context.Context, q *store.Queries, args DeliverArgs) (store.WebhookEndpoint, store.WebhookDelivery, bool, error) {
	peek, err := q.GetDeliveryForSend(ctx, args.DeliveryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.WebhookEndpoint{}, store.WebhookDelivery{}, false, nil
	}
	if err != nil {
		return store.WebhookEndpoint{}, store.WebhookDelivery{}, false, fmt.Errorf("read delivery: %w", err)
	}
	endpoint, err := q.LockWebhookEndpoint(ctx, peek.WebhookEndpoint.ID)
	if err != nil {
		return store.WebhookEndpoint{}, store.WebhookDelivery{}, false, fmt.Errorf("lock endpoint: %w", err)
	}
	d, err := q.LockDelivery(ctx, args.DeliveryID)
	if err != nil {
		return store.WebhookEndpoint{}, store.WebhookDelivery{}, false, fmt.Errorf("lock delivery: %w", err)
	}
	return endpoint, d, current(d, args.Generation), nil
}

func (w *deliver) outcome(ctx context.Context, tx pgx.Tx, q *store.Queries, endpoint store.WebhookEndpoint, d store.WebhookDelivery, now time.Time, args DeliverArgs, res Result) (store.RecordDeliveryAttemptParams, bool, error) {
	p := attempt(d, now, res)
	if res.Succeeded() {
		p.Status = store.WebhookDeliveryStatusSucceeded
		if endpoint.FailingSince == nil {
			return p, true, nil
		}
		if err := q.SetEndpointFailing(ctx, store.SetEndpointFailingParams{ID: endpoint.ID, FailingSince: nil}); err != nil {
			return p, true, fmt.Errorf("clear failing: %w", err)
		}
		return p, true, nil
	}
	p.Status = store.WebhookDeliveryStatusFailed
	turnedOff, err := failing(ctx, q, endpoint, now)
	if err != nil {
		return p, true, err
	}
	if turnedOff {
		log.Ctx(ctx).Warn().Str("webhook_endpoint_id", endpoint.ID.String()).Msg("a webhook endpoint failed for three days and is being turned off")
		return p, true, Enqueue(ctx, w.queue(ctx), tx, NoticeArgs{EndpointID: endpoint.ID}, NoticeArgs{}.InsertOpts())
	}
	next, retry := NextAttempt(args.Attempt, now)
	if !retry || !endpoint.Enabled {
		return p, true, nil
	}
	p.Status, p.NextAttemptAt = store.WebhookDeliveryStatusPending, &next
	opts := DeliverArgs{}.InsertOpts()
	opts.ScheduledAt = next
	return p, true, Enqueue(ctx, w.queue(ctx), tx, DeliverArgs{DeliveryID: d.ID, Generation: d.Generation, Attempt: args.Attempt + 1}, opts)
}

func attempt(d store.WebhookDelivery, now time.Time, res Result) store.RecordDeliveryAttemptParams {
	p := store.RecordDeliveryAttemptParams{ID: d.ID, Attempts: d.Attempts + 1, LastAttemptAt: &now}
	if res.StatusCode != 0 {
		code := int16(res.StatusCode)
		body := res.Body
		p.ResponseStatus, p.ResponseBody = &code, &body
	}
	if code := ErrorCode(res.Err); code != "" {
		p.Error = &code
	}
	return p
}

func failing(ctx context.Context, q *store.Queries, endpoint store.WebhookEndpoint, now time.Time) (bool, error) {
	since := endpoint.FailingSince
	if since == nil {
		since = &now
		if err := q.SetEndpointFailing(ctx, store.SetEndpointFailingParams{ID: endpoint.ID, FailingSince: since}); err != nil {
			return false, fmt.Errorf("mark failing: %w", err)
		}
	}
	if !endpoint.Enabled || now.Sub(*since) < DisableAfter {
		return false, nil
	}
	if err := q.DisableEndpoint(ctx, store.DisableEndpointParams{ID: endpoint.ID, DisabledAt: &now}); err != nil {
		return false, fmt.Errorf("turn the endpoint off: %w", err)
	}
	if err := q.FailPendingDeliveries(ctx, endpoint.ID); err != nil {
		return false, fmt.Errorf("end the endpoint's pending deliveries: %w", err)
	}
	return true, nil
}

func (w *deliver) queue(ctx context.Context) JobQueue {
	if w.jobs != nil {
		return w.jobs
	}
	return river.ClientFromContext[pgx.Tx](ctx)
}

type notice struct {
	river.WorkerDefaults[NoticeArgs]
	db     *pgxpool.Pool
	notify Notify
}

func (w *notice) Work(ctx context.Context, job *river.Job[NoticeArgs]) error {
	endpoint, err := store.New(w.db).GetWebhookEndpoint(ctx, job.Args.EndpointID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read endpoint: %w", err)
	}
	if job.Args.To != "" {
		return w.notify.Send(ctx, endpoint, job.Args.To)
	}
	to, err := w.notify.Recipients(ctx, endpoint)
	if err != nil {
		return err
	}
	each := make([]river.InsertManyParams, 0, len(to))
	for _, address := range to {
		opts := NoticeArgs{}.InsertOpts()
		each = append(each, river.InsertManyParams{Args: NoticeArgs{EndpointID: endpoint.ID, To: address}, InsertOpts: &opts})
	}
	if len(each) == 0 {
		return nil
	}
	if _, err := river.ClientFromContext[pgx.Tx](ctx).InsertMany(ctx, each); err != nil {
		return fmt.Errorf("queue one notice per owner and admin: %w", err)
	}
	return nil
}

type CleanupArgs struct{}

func (CleanupArgs) Kind() string { return "webhooks.events_cleanup" }

func (CleanupArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{Queue: Queue} }

type cleanup struct {
	river.WorkerDefaults[CleanupArgs]
	db   *pgxpool.Pool
	keep time.Duration
}

func (w *cleanup) Work(ctx context.Context, _ *river.Job[CleanupArgs]) error {
	q := store.New(w.db)
	now, err := q.Now(ctx)
	if err != nil {
		return fmt.Errorf("read database time: %w", err)
	}
	n, err := q.DeleteEventsBefore(ctx, now.Add(-w.keep))
	if err != nil {
		return fmt.Errorf("delete old events: %w", err)
	}
	if n > 0 {
		log.Ctx(ctx).Info().Int64("events", n).Msg("deleted events older than the 30 days they are kept")
	}
	return nil
}

type Config struct {
	DB      *pgxpool.Pool
	Secrets Secrets
	Notify  Notify
	Keep    time.Duration
}

func Register(workers *river.Workers, cfg Config) error {
	for _, add := range []func() error{
		func() error {
			return river.AddWorkerSafely(workers, &deliver{db: cfg.DB, sender: NewSender(), secrets: cfg.Secrets})
		},
		func() error { return river.AddWorkerSafely(workers, &notice{db: cfg.DB, notify: cfg.Notify}) },
		func() error { return river.AddWorkerSafely(workers, &cleanup{db: cfg.DB, keep: cfg.Keep}) },
	} {
		if err := add(); err != nil {
			return fmt.Errorf("register a webhook job: %w", err)
		}
	}
	return nil
}

func Periodic() []*river.PeriodicJob {
	return []*river.PeriodicJob{river.NewPeriodicJob(river.PeriodicInterval(time.Hour), func() (river.JobArgs, *river.InsertOpts) {
		opts := CleanupArgs{}.InsertOpts()
		return CleanupArgs{}, &opts
	}, &river.PeriodicJobOpts{ID: CleanupArgs{}.Kind(), RunOnStart: true})}
}

func Queues() map[string]river.QueueConfig {
	return map[string]river.QueueConfig{Queue: {MaxWorkers: workers}}
}

func EventID(id uuid.UUID) string { return publicid.Encode(publicid.Event, id) }
