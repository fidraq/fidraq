package payments

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"go.opentelemetry.io/otel/metric"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
)

type Config struct {
	CheckoutURL     string
	ClientSecretKey []byte
	Events          EventRenderer
}

type Payments struct {
	Intents  *Intents
	Sessions *Sessions
	Links    *Links
	Gateways *Gateways
	Domains  *Domains
	Jobs     *Jobs
	Activity *Activity
	Settings *Settings
	Events   *Events
	Webhooks *WebhookEndpoints
	Notices  *GatewayNotifications
	watching metric.Registration
}

func (p *Payments) Close() error {
	return p.watching.Unregister()
}

type Option func(*core)

func WithResolver(r GatewayResolver) Option {
	return func(c *core) { c.gateways = r }
}

func New(db *pgxpool.Pool, accounts Accounts, jobs JobQueue, adapters *Adapters, cfg Config, options ...Option) (*Payments, error) {
	checkoutURL, err := checkoutBase(cfg.CheckoutURL)
	if err != nil {
		return nil, err
	}
	secrets, err := newClientSecrets(cfg.ClientSecretKey)
	if err != nil {
		return nil, err
	}
	if cfg.Events == nil {
		return nil, errors.New(errNoRendererMessage)
	}
	c := &core{db: db, queries: store.New(db), accounts: accounts, jobs: jobs, gateways: adapters, checkoutURL: checkoutURL, secrets: secrets, events: cfg.Events}
	for _, option := range options {
		option(c)
	}
	watching, err := c.watchUnresolved(meter)
	if err != nil {
		return nil, err
	}
	gateways := &Gateways{c: c, adapters: adapters}
	return &Payments{
		Intents:  &Intents{c: c},
		Sessions: &Sessions{c: c},
		Links:    &Links{c: c},
		Gateways: gateways,
		Domains:  &Domains{c: c},
		Jobs:     &Jobs{c: c, gateways: gateways},
		Activity: &Activity{c: c, now: c.queries.Now},
		Settings: &Settings{c: c},
		Events:   &Events{c: c},
		Webhooks: &WebhookEndpoints{c: c, secrets: adapters.WebhookSecrets()},
		Notices:  &GatewayNotifications{c: c, adapters: adapters},
		watching: watching,
	}, nil
}

func checkoutBase(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("the checkout URL %q must be an http or https URL with a host and nothing after the path", raw)
	}
	return strings.TrimSuffix(u.String(), "/"), nil
}
