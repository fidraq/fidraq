package identity

import (
	"context"
	"fmt"
	"time"

	"github.com/riverqueue/river"
	"github.com/rs/zerolog/log"
)

const (
	cleanupEvery = time.Hour
	Queue        = "identity"
)

type CleanupArgs struct{}

func (CleanupArgs) Kind() string { return "identity.cleanup" }

func (CleanupArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: 3}
}

type cleanupWorker struct {
	river.WorkerDefaults[CleanupArgs]
	auth *Auth
}

func (w *cleanupWorker) Work(ctx context.Context, _ *river.Job[CleanupArgs]) error {
	deleted, err := w.auth.DeleteExpired(ctx)
	if err != nil {
		return err
	}
	log.Ctx(ctx).Info().Int64("deleted", deleted).Msg("deleted expired sessions and sign-ins")
	return nil
}

func (id *Identity) RegisterJobs(workers *river.Workers) error {
	if err := river.AddWorkerSafely(workers, &cleanupWorker{auth: id.Auth}); err != nil {
		return fmt.Errorf("register the identity cleanup job: %w", err)
	}
	return nil
}

func (id *Identity) PeriodicJobs() []*river.PeriodicJob {
	return []*river.PeriodicJob{
		river.NewPeriodicJob(river.PeriodicInterval(cleanupEvery), func() (river.JobArgs, *river.InsertOpts) {
			opts := CleanupArgs{}.InsertOpts()
			return CleanupArgs{}, &opts
		}, &river.PeriodicJobOpts{ID: CleanupArgs{}.Kind(), RunOnStart: true}),
	}
}
