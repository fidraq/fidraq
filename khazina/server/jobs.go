package server

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
	"github.com/riverqueue/rivercontrib/otelriver"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/otel/trace"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/database"
	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments"
	paystore "github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/webhooks"
)

const (
	gatewayWorkers = 4
	alertWorkers   = 2
	jobSoftStop    = 15 * time.Second
	jobRescueAfter = 5 * time.Minute
)

func newInserter(pool *pgxpool.Pool) (*river.Client[pgx.Tx], error) {
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: database.RiverSchema, Logger: riverLogger(), Middleware: []rivertype.Middleware{jobTracing()}})
	if err != nil {
		return nil, fmt.Errorf("set up the job queue: %w", err)
	}
	return client, nil
}

type runnerConfig struct {
	alertWebhook    string
	dashboardOrigin string
	webhookSecrets  webhooks.Secrets
}

func newRunner(pool *pgxpool.Pool, pay *payments.Payments, id *identity.Identity, cfg runnerConfig, sender alerts.Sender) (*river.Client[pgx.Tx], error) {
	alertWebhook := cfg.alertWebhook
	workers := river.NewWorkers()
	if err := pay.Jobs.Register(workers); err != nil {
		return nil, err
	}
	if err := webhooks.Register(workers, webhooks.Config{DB: pool, Secrets: cfg.webhookSecrets, Notify: turnedOff{notices: id.Notices, dashboardOrigin: cfg.dashboardOrigin}, Keep: payments.EventsKept}); err != nil {
		return nil, err
	}
	if err := id.RegisterJobs(workers); err != nil {
		return nil, err
	}
	queues := pay.Jobs.Queues(gatewayWorkers)
	queues[identity.Queue] = river.QueueConfig{MaxWorkers: 1}
	maps.Copy(queues, webhooks.Queues())
	if alertWebhook != "" {
		if err := river.AddWorkerSafely(workers, alerts.NewDeliverWorker(alertWebhook, &http.Client{})); err != nil {
			return nil, fmt.Errorf("register the alert delivery job: %w", err)
		}
		queues[alerts.Queue] = river.QueueConfig{MaxWorkers: alertWorkers}
	}
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Schema:               database.RiverSchema,
		Logger:               riverLogger(),
		Queues:               queues,
		Workers:              workers,
		PeriodicJobs:         slices.Concat(pay.Jobs.Periodic(), id.PeriodicJobs(), webhooks.Periodic()),
		SoftStopTimeout:      jobSoftStop,
		RescueStuckJobsAfter: jobRescueAfter,
		Middleware:           []rivertype.Middleware{jobTracing(), &jobContext{sender: sender}},
	})
	if err != nil {
		return nil, fmt.Errorf("set up the job runner: %w", err)
	}
	return client, nil
}

func jobTracing() *otelriver.Middleware {
	return otelriver.NewMiddleware(&otelriver.MiddlewareConfig{EnableSemanticMetrics: true, EnableTracePropagation: true, EnableWorkSpanJobKindSuffix: true})
}

func riverLogger() *slog.Logger {
	return slog.New(zerolog.NewSlogHandler(log.Logger.Level(max(log.Logger.GetLevel(), zerolog.InfoLevel)).With().Str("component", "river").Logger()))
}

type jobContext struct {
	river.WorkerMiddlewareDefaults
	sender alerts.Sender
}

func (m *jobContext) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	fields := log.Logger.With().Str("job_kind", job.Kind).Int64("job_id", job.ID).Int("job_attempt", job.Attempt)
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		fields = fields.Str("trace_id", sc.TraceID().String()).Str("span_id", sc.SpanID().String())
	}
	logger := fields.Logger()
	ctx = logger.WithContext(ctx)
	if m.sender != nil {
		ctx = alerts.WithSender(ctx, m.sender)
	}
	return doInner(ctx)
}

func withAlerts(sender alerts.Sender) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if sender == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(alerts.WithSender(r.Context(), sender)))
		})
	}
}

type turnedOff struct {
	notices         *identity.Notices
	dashboardOrigin string
}

func (t turnedOff) Recipients(ctx context.Context, e paystore.WebhookEndpoint) ([]string, error) {
	return t.notices.WebhookRecipients(ctx, e.AccountID)
}

func (t turnedOff) Send(ctx context.Context, e paystore.WebhookEndpoint, to string) error {
	mode := "/test"
	if e.Environment == paystore.EnvironmentLive {
		mode = ""
	}
	link := t.dashboardOrigin + "/" + publicid.Encode(publicid.Account, e.AccountID) + mode + "/developers/webhooks/" + publicid.Encode(publicid.Endpoint, e.ID)
	return t.notices.WebhookTurnedOff(ctx, identity.WebhookTurnedOff{AccountID: e.AccountID, Live: e.Environment == paystore.EnvironmentLive, URL: e.URL, Link: link}, to)
}
