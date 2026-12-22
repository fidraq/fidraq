//go:build sandbox

package payments

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs/mpgstest"
	"github.com/fidraq/fidraq/khazina/internal/identity"
	identitystore "github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
	"github.com/fidraq/fidraq/khazina/internal/testutil/seed"
)

const sandboxReturnURL = "https://return.fidraq.test/back"

type sandboxWorld struct {
	t        *testing.T
	ctx      context.Context
	q        *store.Queries
	seed     *seed.Seed
	core     *core
	payments *Payments
	adapters *Adapters
	account  identitystore.Account
	user     identitystore.User
	gateway  *Gateway
}

func newSandboxWorld(t *testing.T) *sandboxWorld {
	t.Parallel()
	cfg := mpgstest.Config(t)
	db := testutil.SetupIsolatedDB(t)
	q := store.New(db.Pool)
	key := make([]byte, 32)
	_, err := rand.Read(key)
	require.NoError(t, err)
	adapters, err := NewAdapters(AdaptersConfig{EncryptionKey: key, RequestLog: NewRequestLog(q)})
	require.NoError(t, err)
	s := seed.New(t, db.Pool)
	account, user := s.AccountWithOwner()
	w := &sandboxWorld{
		t: t, ctx: context.Background(), q: q, seed: s, adapters: adapters, account: account, user: user,
		core: &core{db: db.Pool, queries: q, accounts: identity.NewAccounts(db.Pool), jobs: testutil.Jobs(t, db.Pool), gateways: adapters, secrets: testSecrets, events: testEvents{}},
	}
	w.payments, err = New(db.Pool, identity.NewAccounts(db.Pool), testutil.Jobs(t, db.Pool), adapters, Config{CheckoutURL: "https://checkout.fidraq.test", ClientSecretKey: testSecretKey, Events: testEvents{}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, w.payments.Close()) })
	w.ctx = WithCaller(w.ctx, User{UserID: user.ID})
	w.gateway, err = w.payments.Gateways.Create(w.ctx, CreateGatewayRequest{
		AccountID: account.ID, Environment: store.EnvironmentTest, Type: store.GatewayTypeMpgs,
		Name: "Credimax sandbox", Credentials: Credentials{Host: cfg.Host, MerchantID: cfg.MerchantID, Password: cfg.Password},
	})
	require.NoError(t, err)
	_, err = w.payments.Gateways.Activate(w.ctx, ActivateGatewayRequest{ID: w.gateway.ID})
	require.NoError(t, err)
	return w
}

func (w *sandboxWorld) pay(card string, expiry mpgstest.Expiry) (store.PaymentIntent, store.PaymentAttempt) {
	w.t.Helper()
	intent := w.seed.PaymentIntent(w.account.ID, store.EnvironmentTest)
	w.seed.Session(intent)
	a, err := w.core.insertAttempt(w.ctx, newAttempt{
		IntentID:       intent.ID,
		GatewayID:      w.gateway.ID,
		Method:         store.PaymentMethodTypeCard,
		PayerIP:        netip.MustParseAddr(mpgstest.PublicIP),
		PayerUserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
		IdempotencyKey: uuid.NewString(),
		RequestHash:    make([]byte, 32),
	})
	require.NoError(w.t, err)

	row, err := w.q.GetGateway(w.ctx, w.gateway.ID)
	require.NoError(w.t, err)
	adapter, err := w.adapters.Adapter(w.ctx, row)
	require.NoError(w.t, err)
	tags := gateway.WithTags(w.ctx, gateway.Tags{AccountID: w.account.ID, Environment: gateway.EnvironmentTest, GatewayID: w.gateway.ID, IntentID: &intent.ID})
	cfg, err := adapter.Prepare(tags, gateway.Intent{ID: intent.ID, AmountMinor: intent.AmountMinor, Currency: intent.Currency}, gateway.MethodCard)
	require.NoError(w.t, err)
	session := cfg.Card.(gateway.MPGSHostedSession).SessionID
	require.NoError(w.t, mpgstest.FillCard(w.ctx, mpgstest.Config(w.t), session, card, expiry))

	a, err = w.core.start(w.ctx, a.ID, gateway.StartInput{
		Token:     session,
		ReturnURL: sandboxReturnURL,
		Browser:   gateway.Browser{AcceptHeader: "text/html", Language: "en-US", ScreenWidth: 1920, ScreenHeight: 1080, ColorDepth: 24, TimeZoneOffset: -180},
	})
	require.NoError(w.t, err)
	var next gateway.NextAction
	require.NoError(w.t, json.Unmarshal(a.NextAction, &next))
	require.NotNil(w.t, next.DeviceCheck, "MPGS asks for the device check on every sandbox card that goes on to 3-D Secure")
	pages, err := mpgstest.DeviceCheck(w.ctx, next.DeviceCheck.URL, next.DeviceCheck.Fields)
	require.NoError(w.t, err)
	w.t.Logf("the device check took %d pages", pages)
	a, err = w.core.resume(w.ctx, a.ID, resumedByCustomer)
	require.NoError(w.t, err)
	return intent, a
}

func (w *sandboxWorld) intent(id uuid.UUID) store.PaymentIntent {
	w.t.Helper()
	i, err := w.q.GetPaymentIntent(w.ctx, id)
	require.NoError(w.t, err)
	return i
}

func TestSandboxConnectingAWrongPasswordSaysSo(t *testing.T) {
	w := newSandboxWorld(t)
	cfg := mpgstest.Config(t)

	_, err := w.payments.Gateways.Create(w.ctx, CreateGatewayRequest{
		AccountID: w.account.ID, Environment: store.EnvironmentLive, Type: store.GatewayTypeMpgs,
		Name: "Wrong", Credentials: Credentials{Host: cfg.Host, MerchantID: cfg.MerchantID, Password: "wrong"},
	})

	require.ErrorIs(t, err, gateway.ErrInvalidCredentials)
	var verr *VerificationError
	require.ErrorAs(t, err, &verr)
	require.Equal(t, reason.GatewayCredentialsRefused, verr.Reason)
	require.Nil(t, verr.Gateway.CapabilitiesCheckedAt)
	require.NotNil(t, verr.Gateway.CheckFailedAt)
	require.Contains(t, w.gateway.Capabilities.Currencies, "BHD")
	require.Contains(t, w.gateway.Capabilities.CardBrands, gateway.BrandMastercard)
}

func TestSandboxFrictionlessPayment(t *testing.T) {
	w := newSandboxWorld(t)

	intent, a := w.pay(mpgstest.FrictionlessCard, mpgstest.Approved)

	require.Equal(t, succeeded, a.Status, "failure %v", a.FailureCode)
	require.Equal(t, store.PaymentIntentStatusSucceeded, w.intent(intent.ID).Status)
	require.NotNil(t, a.CaptureSentAt)
	require.Equal(t, store.AuthenticationStatusAuthenticated, ptr.Deref(a.AuthenticationStatus))
	require.NotNil(t, a.ECI)
	var details gateway.PaymentMethodDetails
	require.NoError(t, json.Unmarshal(a.PaymentMethodDetails, &details))
	require.Equal(t, "2346", details.Card.Last4)
	require.Equal(t, "mastercard", details.Card.Brand)
	require.Len(t, details.Card.Country, 3)

	settled, err := w.core.reconcile(w.ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, succeeded, settled.Status)

	rows, err := w.q.ListGatewayRequestsForPaymentIntent(w.ctx, store.ListGatewayRequestsForPaymentIntentParams{PaymentIntentID: &intent.ID, PageSize: 100})
	require.NoError(t, err)
	require.Len(t, rows, 4)
	for _, r := range rows {
		require.Contains(t, r.RequestHeaders, "Authorization: [redacted]")
		require.NotNil(t, r.FinishedAt)
		if r.ResponseBody != nil && strings.Contains(*r.ResponseBody, "aes256Key") {
			require.Contains(t, *r.ResponseBody, `"aes256Key":"[redacted]"`)
		}
	}
}

func TestSandboxChallengePayment(t *testing.T) {
	w := newSandboxWorld(t)
	intent, a := w.pay(mpgstest.ChallengeCard, mpgstest.Approved)
	require.Equal(t, requiresAction, a.Status)
	require.Equal(t, store.PaymentIntentStatusRequiresAction, w.intent(intent.ID).Status)

	early, err := w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(t, err)
	require.Equal(t, requiresAction, early.Status)

	var next gateway.NextAction
	require.NoError(t, json.Unmarshal(early.NextAction, &next))
	_, err = mpgstest.Challenge(w.ctx, next.FormPost.URL, next.FormPost.Fields, mpgstest.Authenticated, sandboxReturnURL)
	require.NoError(t, err)

	paid, err := w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(t, err)
	require.Equal(t, succeeded, paid.Status, "failure %v", paid.FailureCode)
	require.Equal(t, store.PaymentIntentStatusSucceeded, w.intent(intent.ID).Status)
}

func TestSandboxFailedChallengeLetsTheCustomerRetry(t *testing.T) {
	w := newSandboxWorld(t)
	intent, a := w.pay(mpgstest.ChallengeCard, mpgstest.Approved)
	var next gateway.NextAction
	require.NoError(t, json.Unmarshal(a.NextAction, &next))
	_, err := mpgstest.Challenge(w.ctx, next.FormPost.URL, next.FormPost.Fields, mpgstest.Unauthenticated, sandboxReturnURL)
	require.NoError(t, err)

	failedAttempt, err := w.core.resume(w.ctx, a.ID, resumedByServer)
	require.NoError(t, err)
	require.Equal(t, failed, failedAttempt.Status)
	require.Equal(t, "authentication_failed", *failedAttempt.FailureCode)
	require.Equal(t, store.PaymentIntentStatusRequiresPaymentMethod, w.intent(intent.ID).Status)
}

func TestSandboxDeclinedPayment(t *testing.T) {
	w := newSandboxWorld(t)

	intent, a := w.pay(mpgstest.FrictionlessCard, mpgstest.Declined)

	require.Equal(t, failed, a.Status)
	require.Equal(t, "card_declined", *a.FailureCode)
	require.Equal(t, "DECLINED", *a.GatewayFailureCode)
	require.Equal(t, store.PaymentIntentStatusRequiresPaymentMethod, w.intent(intent.ID).Status)
}
