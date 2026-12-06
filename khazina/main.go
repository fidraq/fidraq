package main

import (
	"context"
	"os"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/config"
	"github.com/fidraq/fidraq/khazina/internal/database"
	"github.com/fidraq/fidraq/khazina/server"
)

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

	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatal().Err(err).Msg("failed to load config")
	}

	deps, err := server.InitDependencies(ctx, cfg)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to initialize dependencies")
	}
	err = server.RunServer(ctx, cfg, deps)
	deps.Cleanup()
	if err != nil {
		log.Fatal().Err(err).Msg("the server failed")
	}
}
