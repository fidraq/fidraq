package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/fidraq/fidraq/khazina/internal/config"
	"github.com/fidraq/fidraq/khazina/internal/telemetry"
)

const shutdownGrace = 25 * time.Second

func RunServer(ctx context.Context, cfg *config.Config, deps *dependencies, tel *telemetry.Telemetry) error {
	r := BuildRouter(deps)
	p := new(http.Protocols)
	p.SetHTTP1(true)
	p.SetUnencryptedHTTP2(true)

	srv := &http.Server{
		Addr:         fmt.Sprintf(":%d", cfg.Port),
		Handler:      otelhttp.NewHandler(r, "http", otelhttp.WithServerName("khazina"), otelhttp.WithPublicEndpointFn(func(*http.Request) bool { return true })),
		Protocols:    p,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	ready := &readiness{}
	admin := &http.Server{Addr: cfg.AdminAddr, Handler: adminHandler(tel.Metrics, ready), ReadHeaderTimeout: 5 * time.Second}

	if err := deps.jobs.Start(ctx); err != nil {
		return fmt.Errorf("start the job runner: %w", err)
	}

	failed := make(chan error, 2)
	go func() {
		log.Info().Str("addr", cfg.AdminAddr).Bool("tracing", tel.Tracing).Bool("pushing_metrics", tel.Pushing).Msg("starting the admin listener: /metrics, /livez, /readyz, /debug/pprof")
		if err := admin.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			failed <- fmt.Errorf("listen on the admin address %s: %w", cfg.AdminAddr, err)
		}
	}()
	go func() {
		log.Info().Msgf("starting listener on port: %d", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			failed <- fmt.Errorf("listen on port %d: %w", cfg.Port, err)
		}
	}()
	ready.serving.Store(true)

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	var listenErr error
	select {
	case <-quit:
	case listenErr = <-failed:
		log.Error().Err(listenErr).Msg("the server stopped listening")
	}

	ready.serving.Store(false)
	log.Info().Msg("shutting down server...")
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownGrace)
	defer cancel()

	var wg sync.WaitGroup
	wg.Go(func() {
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Error().Err(err).Msg("server forced to shutdown")
		}
	})
	wg.Go(func() {
		if err := deps.jobs.Stop(shutdownCtx); err != nil {
			log.Error().Err(err).Msg("the job runner did not stop in time; jobs still marked running are retried after the rescue window")
		}
	})
	wg.Wait()
	if err := admin.Shutdown(shutdownCtx); err != nil {
		log.Error().Err(err).Msg("the admin server did not stop cleanly")
	}

	log.Info().Msg("server stopped")
	return listenErr
}
