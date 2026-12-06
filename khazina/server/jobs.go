package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/database"
	"github.com/fidraq/fidraq/khazina/internal/payments"
)

const (
	gatewayWorkers = 4
	alertWorkers   = 2
	jobSoftStop    = 15 * time.Second
	jobRescueAfter = 5 * time.Minute
)

func newInserter(pool *pgxpool.Pool) (*river.Client[pgx.Tx], error) {
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Schema: database.RiverSchema, Logger: riverLogger()})
	if err != nil {
		return nil, fmt.Errorf("set up the job queue: %w", err)
	}
	return client, nil
}

func newRunner(pool *pgxpool.Pool, pay *payments.Payments, alertWebhook string, sender alerts.Sender) (*river.Client[pgx.Tx], error) {
	workers := river.NewWorkers()
	if err := pay.Jobs.Register(workers); err != nil {
		return nil, err
	}
	queues := pay.Jobs.Queues(gatewayWorkers)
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
		PeriodicJobs:         pay.Jobs.Periodic(),
		SoftStopTimeout:      jobSoftStop,
		RescueStuckJobsAfter: jobRescueAfter,
		Middleware:           []rivertype.Middleware{&jobContext{sender: sender}},
	})
	if err != nil {
		return nil, fmt.Errorf("set up the job runner: %w", err)
	}
	return client, nil
}

func riverLogger() *slog.Logger {
	return slog.New(zerolog.NewSlogHandler(log.Logger.With().Str("component", "river").Logger()))
}

type jobContext struct {
	river.WorkerMiddlewareDefaults
	sender alerts.Sender
}

func (m *jobContext) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	logger := log.Logger.With().Str("job_kind", job.Kind).Int64("job_id", job.ID).Int("job_attempt", job.Attempt).Logger()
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
