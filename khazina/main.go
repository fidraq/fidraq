package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/config"
	"github.com/fidraq/fidraq/khazina/internal/database"
	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/telemetry"
	"github.com/fidraq/fidraq/khazina/server"
)

const telemetryFlush = 5 * time.Second

func main() {
	zerolog.TimeFieldFormat = time.RFC3339
	log.Logger = zerolog.New(os.Stderr).With().Timestamp().Logger()
	zerolog.DefaultContextLogger = &log.Logger

	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		migrate()
		return
	}
	serve()
}

func migrate() {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal().Msg("DATABASE_URL is required")
	}
	if err := database.Migrate(context.Background(), dsn); err != nil {
		log.Fatal().Err(err).Msg("migrations failed")
	}
	log.Info().Msg("migrations applied")
}

func serve() {
	ctx := context.Background()
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatal().Err(err).Msg("failed to load config")
	}

	if stopped := migrateUnlessStopped(ctx, cfg.DatabaseURL, quit); stopped {
		log.Info().Msg("asked to stop before the migrations finished; each migration is one transaction, so nothing half done is left")
		return
	}

	tel, err := telemetry.Setup(ctx)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to set up telemetry")
	}
	log.Logger = log.Logger.Output(tel.LogOutput(os.Stderr))
	alerts.CountFromZero(ctx)
	payments.CountFromZero(ctx)
	deps, err := server.InitDependencies(ctx, cfg)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to initialize dependencies")
	}
	err = server.RunServer(ctx, cfg, deps, tel, quit)
	deps.Cleanup()
	flushCtx, cancel := context.WithTimeout(ctx, telemetryFlush)
	if flushErr := tel.Shutdown(flushCtx); flushErr != nil {
		log.Error().Err(flushErr).Msg("telemetry did not flush before exit")
	}
	cancel()
	if err != nil {
		log.Fatal().Err(err).Msg("the server failed")
	}
}

func migrateUnlessStopped(ctx context.Context, dsn string, quit <-chan os.Signal) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- database.Migrate(ctx, dsn) }()
	select {
	case err := <-done:
		if err != nil {
			log.Fatal().Err(err).Msg("migrations failed")
		}
		return false
	case <-quit:
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			log.Error().Err(err).Msg("migrations stopped with an error while shutting down")
		}
		return true
	}
}
