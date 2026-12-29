package server

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"connectrpc.com/connect/v2"
	"connectrpc.com/otelconnect"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/fidraq/fidraq/khazina/internal/clients/email"
	"github.com/fidraq/fidraq/khazina/internal/config"
	"github.com/fidraq/fidraq/khazina/internal/database"
	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/transport/checkout"
	"github.com/fidraq/fidraq/khazina/internal/transport/checkout/pages"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/activityv1"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/authv1"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/developerv1"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/gatewayv1"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/workspacev1"
	"github.com/fidraq/fidraq/khazina/internal/transport/gatewayapi"
	"github.com/fidraq/fidraq/khazina/internal/transport/paymentsapi"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

type dependencies struct {
	httpsOnly      bool
	dbPool         *pgxpool.Pool
	trustedProxies []netip.Prefix
	dashboard      dashboard.Handlers
	payments       *payments.Payments
	checkoutLimits checkout.Limits
	checkoutPages  *checkout.Pages
	hosts          config.Hosts
	jobs           *river.Client[pgx.Tx]
	rpcTracing     connect.ServerInterceptor
	gatewayNotices http.Handler
	paymentsAPI    *paymentsapi.API
}

func (d *dependencies) Cleanup() {
	if err := d.payments.Close(); err != nil {
		log.Error().Err(err).Msg("stop watching unresolved captures")
	}
	d.dbPool.Close()
}

func InitDependencies(ctx context.Context, cfg *config.Config) (*dependencies, error) {
	trustedProxies, err := cfg.ParseTrustedProxies()
	if err != nil {
		return nil, err
	}

	hosts, err := cfg.Hosts()
	if err != nil {
		return nil, err
	}

	dbPool, err := database.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}

	emailer, err := email.NewSMTPEmailer(email.SMTPConfig{From: cfg.MailFrom, Addr: cfg.SMTPAddr, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword})
	if err != nil {
		return nil, err
	}

	allowed, err := cfg.SignInAllowlist()
	if err != nil {
		return nil, err
	}
	id := identity.New(dbPool, emailer, email.NewTemplates(), identity.AllowedEmails(allowed, strings.TrimSpace(cfg.SignInContact)))

	encryptionKey, err := cfg.GetEncryptionKey()
	if err != nil {
		return nil, fmt.Errorf("read the encryption key: %w", err)
	}
	clientSecretKey, err := hkdf.Key(sha256.New, encryptionKey, nil, "fidraq checkout client secrets", 32)
	if err != nil {
		return nil, fmt.Errorf("derive the client secret key: %w", err)
	}
	paymentQueries := store.New(dbPool)
	adapters, err := payments.NewAdapters(payments.AdaptersConfig{EncryptionKey: encryptionKey, RequestLog: payments.NewRequestLog(paymentQueries), APIURL: cfg.APIURL})
	if err != nil {
		return nil, fmt.Errorf("set up the gateway adapters: %w", err)
	}
	inserter, err := newInserter(dbPool)
	if err != nil {
		return nil, err
	}
	pay, err := payments.New(dbPool, id.Accounts, inserter, adapters, payments.Config{CheckoutURL: cfg.CheckoutURL, ClientSecretKey: clientSecretKey, Events: paymentsapi.EventRenderer{}})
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
		DashboardURL:       cfg.DashboardURL,
		Legal: pages.Legal{
			Terms:   pages.Localized{En: cfg.TermsURLEN, Ar: cfg.TermsURLAR},
			Privacy: pages.Localized{En: cfg.PrivacyURLEN, Ar: cfg.PrivacyURLAR},
		},
		Now: time.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("set up the checkout pages: %w", err)
	}

	tracing, err := otelconnect.NewServerInterceptor()
	if err != nil {
		return nil, fmt.Errorf("set up RPC tracing: %w", err)
	}
	rpcTracing := rpc.Observed(tracing)
	runner, err := newRunner(dbPool, pay, id, runnerConfig{dashboardOrigin: hosts.DashboardOrigin, webhookSecrets: adapters.WebhookSecrets()})
	if err != nil {
		return nil, err
	}

	gatewayNotices, err := gatewayapi.New(rpcTracing, pay.Notices, gatewayapi.NewLimits(time.Now))
	if err != nil {
		return nil, err
	}
	keyLimits := paymentsapi.NewKeyLimits(cfg.APIKeyLimit, cfg.APIKeyFailures, time.Now)
	paymentsAPI, err := paymentsapi.New(rpcTracing, servicesOf(pay), paymentsapi.Keys(id.APIKeys, keyLimits))
	if err != nil {
		return nil, err
	}

	return &dependencies{
		dbPool:         dbPool,
		trustedProxies: trustedProxies,
		dashboard: dashboard.Handlers{
			Auth:      authv1.New(id.Auth, cfg.SignInLimit, time.Now),
			Workspace: workspacev1.New(id.Organizations),
			Gateway:   gatewayv1.New(pay.Gateways),
			Requests:  gatewayv1.NewRequests(pay.Intents),
			Activity:  activityv1.New(pay.Activity),
			Developer: developerv1.New(id.APIKeys),
			Webhooks:  developerv1.NewWebhooks(pay.Webhooks),
			Sessions:  dashboard.NewSessionInterceptor(id.Auth, hosts.DashboardOrigin),
		},
		payments:       pay,
		checkoutLimits: limits,
		paymentsAPI:    paymentsAPI,
		checkoutPages:  checkoutPages,
		hosts:          hosts,
		httpsOnly:      cfg.HTTPSOnly(),
		jobs:           runner,
		rpcTracing:     rpcTracing,
		gatewayNotices: gatewayNotices,
	}, nil
}
