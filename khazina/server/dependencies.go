package server

import (
	"context"
	"fmt"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/resendlabs/resend-go"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/clients/email"
	"github.com/fidraq/fidraq/khazina/internal/config"
	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/pkg/jwt"
	"github.com/fidraq/fidraq/khazina/internal/store"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/authv1"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/workspacev1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1/authpbv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1/workspacepbv1connect"
)

type dependencies struct {
	dbPool                *pgxpool.Pool
	dashboardAuthSvc      authpbv1connect.AuthServiceHandler
	dashboardWorkspaceSvc workspacepbv1connect.WorkspaceServiceHandler
	authInterceptor       connect.UnaryInterceptorFunc
}

func (d *dependencies) Cleanup() {
	d.dbPool.Close()
}

func InitDependencies(ctx context.Context, cfg *config.Config) (*dependencies, error) {
	log.Info().Msg("running database migrations...")
	if err := store.RunMigrations(cfg.DatabaseURL); err != nil {
		return nil, fmt.Errorf("failed to run migrations: %w", err)
	}
	log.Info().Msg("migrations completed")

	poolConfig, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("unable to parse db config: %w", err)
	}

	dbPool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create connection pool: %w", err)
	}

	queries := store.NewTransactionQuerier(dbPool)

	emailer, err := initEmailer(cfg)
	if err != nil {
		return nil, err
	}

	jwtIssuer, jwtVerifier, err := jwt.ParseJWTPrivateKey(cfg.JWTPrivateKey)
	if err != nil {
		return nil, fmt.Errorf("failed to parse jwt private key: %w", err)
	}

	id := identity.New(dbPool, queries, emailer, email.NewTemplates(cfg.DashboardURL), jwtIssuer, jwtVerifier)

	return &dependencies{
		dbPool:                dbPool,
		dashboardAuthSvc:      authv1.New(id.Auth),
		dashboardWorkspaceSvc: workspacev1.New(id.Organizations),
		authInterceptor:       dashboard.NewAuthTokenInterceptor(jwtVerifier),
	}, nil
}

func initEmailer(cfg *config.Config) (email.Emailer, error) {
	switch cfg.Emailer {
	case string(email.EmailerName_Resend):
		return email.NewResendEmailer(resend.NewClient(cfg.ResendAPIKey)), nil
	case string(email.EmailerName_Stdout):
		return email.NewStdoutEmailer(), nil
	default:
		return nil, fmt.Errorf("emailer is not expected: %v", cfg.Emailer)
	}
}
