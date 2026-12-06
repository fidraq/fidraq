package server

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"fmt"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/resend/resend-go/v3"

	"github.com/fidraq/fidraq/khazina/internal/clients/email"
	"github.com/fidraq/fidraq/khazina/internal/config"
	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/pkg/jwt"
	"github.com/fidraq/fidraq/khazina/internal/store"
	"github.com/fidraq/fidraq/khazina/internal/transport/checkout"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/authv1"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/gatewayv1"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/workspacev1"
)

type dependencies struct {
	dbPool         *pgxpool.Pool
	trustedProxies []netip.Prefix
	dashboard      dashboard.Handlers
	payments       *payments.Payments
	jwtVerifier    *jwt.Verifier
	checkoutLimits checkout.Limits
	checkoutPages  *checkout.Pages
}

func (d *dependencies) Cleanup() {
	d.dbPool.Close()
}

func InitDependencies(ctx context.Context, cfg *config.Config) (*dependencies, error) {
	trustedProxies, err := cfg.ParseTrustedProxies()
	if err != nil {
		return nil, err
	}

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

	encryptionKey, err := cfg.GetEncryptionKey()
	if err != nil {
		return nil, fmt.Errorf("read the encryption key: %w", err)
	}
	clientSecretKey, err := hkdf.Key(sha256.New, encryptionKey, nil, "fidraq checkout client secrets", 32)
	if err != nil {
		return nil, fmt.Errorf("derive the client secret key: %w", err)
	}
	paymentQueries := store.New(dbPool)
	adapters, err := payments.NewAdapters(payments.AdaptersConfig{EncryptionKey: encryptionKey, RequestLog: payments.NewRequestLog(paymentQueries)})
	if err != nil {
		return nil, fmt.Errorf("set up the gateway adapters: %w", err)
	}
	pay, err := payments.New(dbPool, paymentQueries, adapters, payments.Config{CheckoutURL: cfg.CheckoutURL, ClientSecretKey: clientSecretKey})
	if err != nil {
		return nil, fmt.Errorf("set up payments: %w", err)
	}
	limits := checkout.NewLimits(cfg.CheckoutLimit, time.Now)
	checkoutPages, err := checkout.NewPages(checkout.PagesConfig{
		Sessions:           pay.Sessions,
		Intents:            pay.Intents,
		Links:              pay.Links,
		Limits:             limits,
		LinkOpensPerMinute: cfg.LinkOpenLimit,
		CheckoutURL:        cfg.CheckoutURL,
		Now:                time.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("set up the checkout pages: %w", err)
	}

	return &dependencies{
		dbPool:         dbPool,
		trustedProxies: trustedProxies,
		dashboard: dashboard.Handlers{
			Auth:            authv1.New(id.Auth),
			Workspace:       workspacev1.New(id.Organizations),
			Gateway:         gatewayv1.New(pay.Gateways),
			AuthInterceptor: dashboard.NewAuthTokenInterceptor(jwtVerifier),
		},
		payments:       pay,
		jwtVerifier:    jwtVerifier,
		checkoutLimits: limits,
		checkoutPages:  checkoutPages,
	}, nil
}

func initEmailer(cfg *config.Config) (email.Emailer, error) {
	switch cfg.Emailer {
	case string(email.EmailerName_Resend):
		return email.NewResendEmailer(resend.NewClient(cfg.ResendAPIKey)), nil
	case string(email.EmailerName_Stdout):
		return email.NewStdoutEmailer(), nil
	case string(email.EmailerName_SMTP):
		return email.NewSMTPEmailer(email.SMTPConfig{Addr: cfg.SMTPAddr, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword})
	default:
		return nil, fmt.Errorf("emailer is not expected: %v", cfg.Emailer)
	}
}
