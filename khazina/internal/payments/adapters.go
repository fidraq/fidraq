package payments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/google/uuid"

	mpgsclient "github.com/fidraq/fidraq/khazina/internal/clients/mpgs"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/mpgs"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/crypto"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

const (
	gatewayCallTimeout = 30 * time.Second
	currentKeyVersion  = byte(1)
)

type Credentials struct {
	Host            string
	MerchantID      string
	Password        string
	NotificationURL string
}

type gatewayConfig struct {
	Host       string `json:"host"`
	MerchantID string `json:"merchant_id"`
}

type gatewayKind struct {
	assets    func(gatewayConfig) gateway.ClientAssets
	check     func(Credentials) error
	build     func(Credentials, *http.Client) (gateway.Adapter, error)
	redaction gateway.Redaction
	notice    func(header func(string) string, body []byte, secret string) (gateway.Notification, error)
	secret    func(string) bool
}

type AdaptersConfig struct {
	EncryptionKey []byte
	RequestLog    gateway.RequestLog
	APIURL        string
}

type Adapters struct {
	keys       map[byte][]byte
	requestLog gateway.RequestLog
	transport  http.RoundTripper
	kinds      map[store.GatewayType]gatewayKind
	apiURL     string
	reachable  bool
}

func NewAdapters(cfg AdaptersConfig) (*Adapters, error) {
	if len(cfg.EncryptionKey) != 32 {
		return nil, crypto.ErrInvalidKey
	}
	return &Adapters{
		keys:       map[byte][]byte{currentKeyVersion: cfg.EncryptionKey},
		requestLog: cfg.RequestLog,
		apiURL:     strings.TrimSuffix(cfg.APIURL, "/"),
		reachable:  publicWebhookURL(cfg.APIURL) == nil,
		transport:  otelhttp.NewTransport(originOnly{next: http.DefaultTransport}, otelhttp.WithPropagators(propagation.NewCompositeTextMapPropagator())),
		kinds: map[store.GatewayType]gatewayKind{
			store.GatewayTypeMpgs: {
				assets: func(cfg gatewayConfig) gateway.ClientAssets {
					return gateway.ClientAssets{
						Origins: []string{mpgsclient.Origin(cfg.Host)},
						Scripts: []string{mpgsclient.SessionScriptURL(cfg.Host, cfg.MerchantID)},
					}
				},
				check: func(c Credentials) error {
					return mpgs.CheckCredentials(c.Host, c.MerchantID, c.Password)
				},
				build:     buildMPGS,
				redaction: mpgs.Redaction,
				notice:    mpgs.ReadNotification,
				secret:    func(s string) bool { return len(s) == mpgs.NotificationSecret },
			},
		},
	}, nil
}

func buildMPGS(c Credentials, httpClient *http.Client) (gateway.Adapter, error) {
	client, err := mpgsclient.New(mpgsclient.Config{Host: c.Host, MerchantID: c.MerchantID, Password: c.Password}, httpClient)
	if err != nil {
		return nil, err
	}
	return mpgs.New(client, c.NotificationURL), nil
}

func (a *Adapters) Adapter(_ context.Context, g store.Gateway) (gateway.Adapter, error) {
	creds, err := a.credentials(g)
	if err != nil {
		return nil, err
	}
	return a.build(g.Type, creds)
}

func (a *Adapters) ClientAssets(g store.Gateway) (gateway.ClientAssets, error) {
	cfg, err := readConfig(g)
	if err != nil {
		return gateway.ClientAssets{}, err
	}
	k, err := a.kind(g.Type)
	if err != nil {
		return gateway.ClientAssets{}, err
	}
	return k.assets(cfg), nil
}

func (a *Adapters) kind(t store.GatewayType) (gatewayKind, error) {
	k, ok := a.kinds[t]
	if !ok {
		return gatewayKind{}, invalid(reason.GatewayTypeUnknown, reason.Params{"type": string(t)})
	}
	return k, nil
}

func (a *Adapters) check(t store.GatewayType, creds Credentials) error {
	k, err := a.kind(t)
	if err != nil {
		return err
	}
	return credentialProblem(k.check(creds), creds)
}

func credentialProblem(err error, creds Credentials) error {
	var bad *gateway.CredentialError
	if !errors.As(err, &bad) {
		return err
	}
	switch bad.Field {
	case gateway.CredentialHost:
		return invalid(reason.GatewayHostInvalid, reason.Params{"host": creds.Host}).because(err)
	case gateway.CredentialMerchantID:
		return invalid(reason.GatewayMerchantIDInvalid).because(err)
	default:
		return invalid(reason.GatewayPasswordInvalid, reason.Params{"count": strconv.Itoa(bad.MaxLength)}).because(err)
	}
}

func (a *Adapters) build(t store.GatewayType, creds Credentials) (gateway.Adapter, error) {
	if err := a.check(t, creds); err != nil {
		return nil, err
	}
	k, err := a.kind(t)
	if err != nil {
		return nil, err
	}
	return k.build(creds, gateway.NewHTTPClient(a.requestLog, k.redaction, gatewayCallTimeout, a.transport))
}

func readConfig(g store.Gateway) (gatewayConfig, error) {
	var cfg gatewayConfig
	if err := json.Unmarshal(g.Config, &cfg); err != nil {
		return gatewayConfig{}, fmt.Errorf("read gateway %s config: %w", g.ID, err)
	}
	return cfg, nil
}

func (a *Adapters) credentials(g store.Gateway) (Credentials, error) {
	cfg, err := readConfig(g)
	if err != nil {
		return Credentials{}, err
	}
	password, err := a.open(g.ID, g.Secret)
	if err != nil {
		return Credentials{}, fmt.Errorf("decrypt gateway %s password: %w", g.ID, err)
	}
	return Credentials{Host: cfg.Host, MerchantID: cfg.MerchantID, Password: password, NotificationURL: a.notificationURL(g)}, nil
}

func boundTo(version byte, gatewayID uuid.UUID) []byte {
	return append([]byte{version}, gatewayID[:]...)
}

func (a *Adapters) seal(gatewayID uuid.UUID, password string) ([]byte, error) {
	sealed, err := crypto.EncryptBound([]byte(password), a.keys[currentKeyVersion], boundTo(currentKeyVersion, gatewayID))
	if err != nil {
		return nil, err
	}
	return append([]byte{currentKeyVersion}, sealed...), nil
}

func (a *Adapters) open(gatewayID uuid.UUID, secret []byte) (string, error) {
	if len(secret) < 2 {
		return "", errors.New("stored secret is too short to hold a key version")
	}
	key, ok := a.keys[secret[0]]
	if !ok {
		return "", fmt.Errorf("stored secret uses key version %d, which this server does not have", secret[0])
	}
	plain, err := crypto.DecryptBound(secret[1:], key, boundTo(secret[0], gatewayID))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

type originOnly struct{ next http.RoundTripper }

func (o originOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	trace.SpanFromContext(req.Context()).SetAttributes(semconv.URLFull(req.URL.Scheme + "://" + req.URL.Host))
	return o.next.RoundTrip(req)
}

type WebhookSecrets struct{ a *Adapters }

func (a *Adapters) WebhookSecrets() WebhookSecrets { return WebhookSecrets{a: a} }

func webhookBound(version byte, endpointID uuid.UUID) []byte {
	return append(append([]byte{version}, "webhook_endpoint:"...), endpointID[:]...)
}

func (w WebhookSecrets) Seal(endpointID uuid.UUID, secret string) ([]byte, error) {
	sealed, err := crypto.EncryptBound([]byte(secret), w.a.keys[currentKeyVersion], webhookBound(currentKeyVersion, endpointID))
	if err != nil {
		return nil, err
	}
	return append([]byte{currentKeyVersion}, sealed...), nil
}

func (w WebhookSecrets) Open(endpointID uuid.UUID, sealed []byte) (string, error) {
	if len(sealed) < 2 {
		return "", errors.New("stored webhook secret is too short to hold a key version")
	}
	key, ok := w.a.keys[sealed[0]]
	if !ok {
		return "", fmt.Errorf("stored webhook secret uses key version %d, which this server does not have", sealed[0])
	}
	plain, err := crypto.DecryptBound(sealed[1:], key, webhookBound(sealed[0], endpointID))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func NotificationPath(gatewayID uuid.UUID) string {
	return "/v1/gateways/" + publicid.Encode(publicid.Gateway, gatewayID) + "/notifications"
}

func (a *Adapters) notificationURL(g store.Gateway) string {
	if g.NotificationSecret == nil || !a.reachable {
		return ""
	}
	return a.apiURL + NotificationPath(g.ID)
}

func notificationBound(version byte, gatewayID uuid.UUID) []byte {
	return append(append([]byte{version}, "gateway_notification:"...), gatewayID[:]...)
}

func (a *Adapters) sealNotificationSecret(gatewayID uuid.UUID, secret string) ([]byte, error) {
	sealed, err := crypto.EncryptBound([]byte(secret), a.keys[currentKeyVersion], notificationBound(currentKeyVersion, gatewayID))
	if err != nil {
		return nil, err
	}
	return append([]byte{currentKeyVersion}, sealed...), nil
}

func (a *Adapters) openNotificationSecret(gatewayID uuid.UUID, sealed []byte) (string, error) {
	if len(sealed) < 2 {
		return "", errors.New("stored notification secret is too short to hold a key version")
	}
	key, ok := a.keys[sealed[0]]
	if !ok {
		return "", fmt.Errorf("stored notification secret uses key version %d, which this server does not have", sealed[0])
	}
	plain, err := crypto.DecryptBound(sealed[1:], key, notificationBound(sealed[0], gatewayID))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (a *Adapters) validNotificationSecret(t store.GatewayType, secret string) (bool, error) {
	k, err := a.kind(t)
	if err != nil {
		return false, err
	}
	return k.secret != nil && k.secret(secret), nil
}

func (a *Adapters) readNotification(g store.Gateway, header func(string) string, body []byte) (gateway.Notification, error) {
	k, err := a.kind(g.Type)
	if err != nil {
		return gateway.Notification{}, err
	}
	if k.notice == nil || g.NotificationSecret == nil {
		return gateway.Notification{}, gateway.ErrNotificationRefused
	}
	secret, err := a.openNotificationSecret(g.ID, g.NotificationSecret)
	if err != nil {
		return gateway.Notification{}, fmt.Errorf("decrypt gateway %s notification secret: %w", g.ID, err)
	}
	return k.notice(header, body, secret)
}
