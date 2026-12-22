package server

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	developerpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1/developerv1connect"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1/paymentsv1connect"
)

var secretShape = regexp.MustCompile(`^sk_(test|live)_[0-9A-Za-z]{49}$`)

type server struct {
	keys     developerv1connect.ApiKeyServiceClient
	sessions paymentsv1connect.CheckoutSessionServiceClient
	intents  paymentsv1connect.PaymentIntentServiceClient
	links    paymentsv1connect.PaymentLinkServiceClient
	domains  paymentsv1connect.PaymentMethodDomainServiceClient
	settings paymentsv1connect.PaymentSettingsServiceClient
	events   paymentsv1connect.EventServiceClient
	webhooks developerv1connect.WebhookEndpointServiceClient
}

func (a *api) server() server {
	public := connect.NewClient(connecthttp.NewTransport(http.DefaultClient, a.url))
	dash := connect.NewClient(connecthttp.NewTransport(http.DefaultClient, a.url+dashboardAPIPath))
	return server{
		keys:     developerv1connect.NewApiKeyServiceClient(dash),
		sessions: paymentsv1connect.NewCheckoutSessionServiceClient(public),
		intents:  paymentsv1connect.NewPaymentIntentServiceClient(public),
		links:    paymentsv1connect.NewPaymentLinkServiceClient(public),
		domains:  paymentsv1connect.NewPaymentMethodDomainServiceClient(public),
		settings: paymentsv1connect.NewPaymentSettingsServiceClient(public),
		events:   paymentsv1connect.NewEventServiceClient(public),
		webhooks: developerv1connect.NewWebhookEndpointServiceClient(dash),
	}
}

func (a *api) newKey(as context.Context, env developerpbv1.Environment, name string) (*developerpbv1.ApiKey, error) {
	return a.server().keys.CreateApiKey(as, &developerpbv1.CreateApiKeyRequest{AccountId: a.accountID(), Environment: env, DisplayName: name})
}

func (a *api) key(env developerpbv1.Environment) string {
	a.t.Helper()
	key, err := a.newKey(a.asMerchant(), env, "Shop server")
	require.NoError(a.t, err)
	return key.Secret
}

func withKey(ctx context.Context, secret string) context.Context {
	return with(ctx, map[string]string{"Authorization": "Bearer " + secret, "X-Forwarded-For": "203.0.113.9"})
}

func keySession() *paymentspbv1.CreateCheckoutSessionRequest {
	return &paymentspbv1.CreateCheckoutSessionRequest{UiMode: paymentspbv1.UiMode_UI_MODE_HOSTED_PAGE, Amount: "4.250", CurrencyCode: "BHD", Description: "Order 1042", Ttl: durationpb.New(time.Hour)}
}

func TestAKeyIsShownOnceAndListedWithoutItsSecret(t *testing.T) {
	a := newAPI(t, 100)
	created, err := a.newKey(a.asMerchant(), developerpbv1.Environment_ENVIRONMENT_TEST, "  Shop server  ")
	require.NoError(t, err)
	require.Regexp(t, secretShape, created.Secret)
	require.True(t, strings.HasPrefix(created.Secret, "sk_test_"))
	require.Equal(t, "Shop server", created.DisplayName)
	require.Equal(t, created.Secret[len(created.Secret)-4:], created.SecretHint)
	require.Equal(t, a.user.Email, created.Creator.Email)
	require.Nil(t, created.LastUseTime)

	live, err := a.newKey(a.asMerchant(), developerpbv1.Environment_ENVIRONMENT_LIVE, "Live server")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(live.Secret, "sk_live_"))
	require.NotEqual(t, created.Secret, live.Secret)

	listed, err := a.server().keys.ListApiKeys(a.asMerchant(), &developerpbv1.ListApiKeysRequest{AccountId: a.accountID(), Environment: developerpbv1.Environment_ENVIRONMENT_TEST})
	require.NoError(t, err)
	require.Len(t, listed.ApiKeys, 1, "each mode lists only its own keys")
	require.Equal(t, created.Id, listed.ApiKeys[0].Id)
	require.Empty(t, listed.ApiKeys[0].Secret, "the secret is never shown again")

	var stored int
	require.NoError(t, a.db.QueryRow(a.ctx, "SELECT count(*) FROM identity.api_keys WHERE position($1::bytea in secret_hash) > 0", []byte(created.Secret)).Scan(&stored))
	require.Zero(t, stored, "only a hash of the secret is stored")
}

func TestOnlyOwnersAndAdminsManageKeys(t *testing.T) {
	a := newAPI(t, 100)
	key, err := a.newKey(a.asMerchant(), developerpbv1.Environment_ENVIRONMENT_TEST, "Shop server")
	require.NoError(t, err)

	member := a.as(a.signIn("member@example.com"))
	a.join("member@example.com", a.account.OrganizationID, "member")
	_, err = a.newKey(member, developerpbv1.Environment_ENVIRONMENT_TEST, "Mine")
	require.Equal(t, "ROLE_NOT_ALLOWED", explain(t, err).reason)
	_, err = a.server().keys.ListApiKeys(member, &developerpbv1.ListApiKeysRequest{AccountId: a.accountID(), Environment: developerpbv1.Environment_ENVIRONMENT_TEST})
	require.Equal(t, "ROLE_NOT_ALLOWED", explain(t, err).reason, "members can't even see keys")
	_, err = a.server().keys.DeleteApiKey(member, &developerpbv1.DeleteApiKeyRequest{ApiKeyId: key.Id})
	require.Equal(t, "ROLE_NOT_ALLOWED", explain(t, err).reason)

	stranger := a.stranger()
	_, err = a.newKey(stranger, developerpbv1.Environment_ENVIRONMENT_TEST, "Mine")
	require.Equal(t, "NOT_FOUND", explain(t, err).reason)
	_, err = a.server().keys.DeleteApiKey(stranger, &developerpbv1.DeleteApiKeyRequest{ApiKeyId: key.Id})
	require.Equal(t, "NOT_FOUND", explain(t, err).reason, "another organization's key doesn't exist for you")

	admin := a.as(a.signIn("admin@example.com"))
	a.join("admin@example.com", a.account.OrganizationID, "admin")
	_, err = a.newKey(admin, developerpbv1.Environment_ENVIRONMENT_TEST, "Admin's")
	require.NoError(t, err)
}

func TestAKeyDecidesItsAccountAndMode(t *testing.T) {
	a := newAPI(t, 100)
	secret := a.key(developerpbv1.Environment_ENVIRONMENT_TEST)
	srv := a.server()
	as := withKey(a.ctx, secret)

	cs, err := srv.sessions.CreateCheckoutSession(as, keySession())
	require.NoError(t, err, "no account_id and no environment: the key decides both")
	require.Equal(t, a.accountID(), cs.AccountId)
	require.Equal(t, paymentspbv1.Environment_ENVIRONMENT_TEST, cs.Environment)

	got, err := srv.intents.GetPaymentIntent(as, &paymentspbv1.GetPaymentIntentRequest{PaymentIntentId: cs.PaymentIntent.Id})
	require.NoError(t, err)
	require.Equal(t, cs.PaymentIntent.Id, got.Id)
	listed, err := srv.intents.ListPaymentIntents(as, &paymentspbv1.ListPaymentIntentsRequest{})
	require.NoError(t, err)
	require.Len(t, listed.PaymentIntents, 1)

	same := keySession()
	same.AccountId, same.Environment = a.accountID(), paymentspbv1.Environment_ENVIRONMENT_TEST
	_, err = srv.sessions.CreateCheckoutSession(as, same)
	require.NoError(t, err, "sending the key's own account and mode is fine")

	other, _ := a.seed.AccountWithOwner()
	wrongAccount := keySession()
	wrongAccount.AccountId = publicid.Encode(publicid.Account, other.ID)
	_, err = srv.sessions.CreateCheckoutSession(as, wrongAccount)
	require.Equal(t, "API_KEY_ACCOUNT_MISMATCH", explain(t, err).reason)

	wrongMode := keySession()
	wrongMode.Environment = paymentspbv1.Environment_ENVIRONMENT_LIVE
	_, err = srv.sessions.CreateCheckoutSession(as, wrongMode)
	require.Equal(t, "API_KEY_TEST_ONLY", explain(t, err).reason)
	_, err = srv.intents.ListPaymentIntents(withKey(a.ctx, a.key(developerpbv1.Environment_ENVIRONMENT_LIVE)), &paymentspbv1.ListPaymentIntentsRequest{Environment: paymentspbv1.Environment_ENVIRONMENT_TEST})
	require.Equal(t, "API_KEY_LIVE_ONLY", explain(t, err).reason)

	live := withKey(a.ctx, a.key(developerpbv1.Environment_ENVIRONMENT_LIVE))
	_, err = srv.intents.GetPaymentIntent(live, &paymentspbv1.GetPaymentIntentRequest{PaymentIntentId: cs.PaymentIntent.Id})
	require.Equal(t, "NOT_FOUND", explain(t, err).reason, "a live key never sees the same account's test payments")
	liveList, err := srv.intents.ListPaymentIntents(live, &paymentspbv1.ListPaymentIntentsRequest{})
	require.NoError(t, err)
	require.Empty(t, liveList.PaymentIntents)

	theirs := a.seed.PaymentIntent(other.ID, store.EnvironmentTest)
	_, err = srv.intents.GetPaymentIntent(as, &paymentspbv1.GetPaymentIntentRequest{PaymentIntentId: publicid.Encode(publicid.Intent, theirs.ID)})
	require.Equal(t, "NOT_FOUND", explain(t, err).reason, "another account's payment doesn't exist for the key")

	_, err = srv.intents.ListGatewayRequests(as, &paymentspbv1.ListGatewayRequestsRequest{PaymentIntentId: cs.PaymentIntent.Id})
	require.Equal(t, "DASHBOARD_ONLY", explain(t, err).reason, "raw bank requests stay in the dashboard")
}

func TestTheDashboardStillSendsAccountAndMode(t *testing.T) {
	a := newAPI(t, 100)
	_, err := a.sessions.CreateCheckoutSession(a.asMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{UiMode: paymentspbv1.UiMode_UI_MODE_HOSTED_PAGE, Amount: "1.000", CurrencyCode: "BHD"})
	require.Equal(t, "FIELD_REQUIRED", explain(t, err).reason)
	require.Equal(t, "account_id", explain(t, err).metadata["field"])
}

func TestARevokedKeyStopsAtOnce(t *testing.T) {
	a := newAPI(t, 100)
	key, err := a.newKey(a.asMerchant(), developerpbv1.Environment_ENVIRONMENT_TEST, "Old server")
	require.NoError(t, err)
	as := withKey(a.ctx, key.Secret)
	_, err = a.server().intents.ListPaymentIntents(as, &paymentspbv1.ListPaymentIntentsRequest{})
	require.NoError(t, err)

	_, err = a.server().keys.DeleteApiKey(a.asMerchant(), &developerpbv1.DeleteApiKeyRequest{ApiKeyId: key.Id})
	require.NoError(t, err)
	_, err = a.server().intents.ListPaymentIntents(as, &paymentspbv1.ListPaymentIntentsRequest{})
	require.Equal(t, "API_KEY_INVALID", explain(t, err).reason)
	_, err = a.server().keys.DeleteApiKey(a.asMerchant(), &developerpbv1.DeleteApiKeyRequest{ApiKeyId: key.Id})
	require.Equal(t, "NOT_FOUND", explain(t, err).reason, "a revoked key is gone")
}

func TestBadKeysAreRefusedAndSlowedDownWithoutBlockingGoodOnes(t *testing.T) {
	a := newAPI(t, 3)
	good := a.key(developerpbv1.Environment_ENVIRONMENT_TEST)
	tampered := good[:len(good)-1] + map[bool]string{true: "A", false: "B"}[strings.HasSuffix(good, "B")]
	gone, err := a.newKey(a.asMerchant(), developerpbv1.Environment_ENVIRONMENT_TEST, "Gone")
	require.NoError(t, err)
	_, err = a.server().keys.DeleteApiKey(a.asMerchant(), &developerpbv1.DeleteApiKeyRequest{ApiKeyId: gone.Id})
	require.NoError(t, err)
	for _, secret := range []string{tampered, gone.Secret, "sk_test_short"} {
		_, err := a.server().intents.ListPaymentIntents(withKey(a.ctx, secret), &paymentspbv1.ListPaymentIntentsRequest{})
		require.Equal(t, "API_KEY_INVALID", explain(t, err).reason, secret)
	}
	_, err = a.server().intents.ListPaymentIntents(withKey(a.ctx, tampered), &paymentspbv1.ListPaymentIntentsRequest{})
	require.Equal(t, "RATE_LIMITED", explain(t, err).reason, "an address that keeps sending bad keys is slowed down")
	_, err = a.server().intents.ListPaymentIntents(withKey(a.ctx, good), &paymentspbv1.ListPaymentIntentsRequest{})
	require.NoError(t, err, "a valid key from the same address still works, so a shared address can't lock a merchant out")
}

func TestAKeyIsRateLimitedOnItsOwn(t *testing.T) {
	a := newAPI(t, 2)
	secret := a.key(developerpbv1.Environment_ENVIRONMENT_TEST)
	for range 2 {
		_, err := a.server().intents.ListPaymentIntents(withKey(a.ctx, secret), &paymentspbv1.ListPaymentIntentsRequest{})
		require.NoError(t, err)
	}
	_, err := a.server().intents.ListPaymentIntents(withKey(a.ctx, secret), &paymentspbv1.ListPaymentIntentsRequest{})
	require.Equal(t, "RATE_LIMITED", explain(t, err).reason)
	_, err = a.server().intents.ListPaymentIntents(withKey(a.ctx, a.key(developerpbv1.Environment_ENVIRONMENT_TEST)), &paymentspbv1.ListPaymentIntentsRequest{})
	require.NoError(t, err, "another key has its own allowance")
}

func TestLastUsedIsWrittenAtMostOnceAMinute(t *testing.T) {
	a := newAPI(t, 100)
	key, err := a.newKey(a.asMerchant(), developerpbv1.Environment_ENVIRONMENT_TEST, "Shop server")
	require.NoError(t, err)
	as := withKey(a.ctx, key.Secret)
	lastUsed := func() *time.Time {
		var at *time.Time
		require.NoError(t, a.db.QueryRow(a.ctx, "SELECT last_used_at FROM identity.api_keys WHERE id = $1", a.decodeKey(key.Id)).Scan(&at))
		return at
	}
	_, err = a.server().intents.ListPaymentIntents(as, &paymentspbv1.ListPaymentIntentsRequest{})
	require.NoError(t, err)
	first := lastUsed()
	require.NotNil(t, first)
	_, err = a.server().intents.ListPaymentIntents(as, &paymentspbv1.ListPaymentIntentsRequest{})
	require.NoError(t, err)
	require.Equal(t, *first, *lastUsed(), "a second call within the minute writes nothing")

	listed, err := a.server().keys.ListApiKeys(a.asMerchant(), &developerpbv1.ListApiKeysRequest{AccountId: a.accountID(), Environment: developerpbv1.Environment_ENVIRONMENT_TEST})
	require.NoError(t, err)
	require.NotNil(t, listed.ApiKeys[0].LastUseTime)
}

func TestAnAccountHasAtMostTwentyActiveKeysPerMode(t *testing.T) {
	a := newAPI(t, 100)
	var last *developerpbv1.ApiKey
	for i := range 20 {
		key, err := a.newKey(a.asMerchant(), developerpbv1.Environment_ENVIRONMENT_TEST, "Server "+string(rune('A'+i)))
		require.NoError(t, err)
		last = key
	}
	_, err := a.newKey(a.asMerchant(), developerpbv1.Environment_ENVIRONMENT_TEST, "One more")
	require.Equal(t, "API_KEYS_EXHAUSTED", explain(t, err).reason)
	_, err = a.newKey(a.asMerchant(), developerpbv1.Environment_ENVIRONMENT_LIVE, "Live is counted apart")
	require.NoError(t, err)

	_, err = a.server().keys.DeleteApiKey(a.asMerchant(), &developerpbv1.DeleteApiKeyRequest{ApiKeyId: last.Id})
	require.NoError(t, err)
	_, err = a.newKey(a.asMerchant(), developerpbv1.Environment_ENVIRONMENT_TEST, "After revoking one")
	require.NoError(t, err)
}

func (a *api) decodeKey(id string) uuid.UUID {
	a.t.Helper()
	decoded, err := publicid.Decode(publicid.APIKey, id)
	require.NoError(a.t, err)
	return decoded
}

func TestAKeyNeverReachesTheOtherModeOrAnotherAccountThroughAnyCall(t *testing.T) {
	a := newAPI(t, 100)
	srv := a.server()
	cs := a.session()
	link := a.link(true)
	domain := a.addDomain("shop.example.com", paymentspbv1.Environment_ENVIRONMENT_TEST)

	own := withKey(a.ctx, a.key(developerpbv1.Environment_ENVIRONMENT_TEST))
	_, err := srv.sessions.GetCheckoutSession(own, &paymentspbv1.GetCheckoutSessionRequest{CheckoutSessionId: cs.Id})
	require.NoError(t, err)
	_, err = srv.links.GetPaymentLink(own, &paymentspbv1.GetPaymentLinkRequest{PaymentLinkId: link.Id})
	require.NoError(t, err)
	_, err = srv.domains.GetPaymentMethodDomain(own, &paymentspbv1.GetPaymentMethodDomainRequest{PaymentMethodDomainId: domain.Id})
	require.NoError(t, err)

	other, owner := a.seed.AccountWithOwner()
	strangerKey, err := a.server().keys.CreateApiKey(a.as(a.signIn(owner.Email)), &developerpbv1.CreateApiKeyRequest{AccountId: publicid.Encode(publicid.Account, other.ID), Environment: developerpbv1.Environment_ENVIRONMENT_TEST, DisplayName: "Theirs"})
	require.NoError(t, err)
	callers := map[string]context.Context{
		"a live key of the same account": withKey(a.ctx, a.key(developerpbv1.Environment_ENVIRONMENT_LIVE)),
		"a test key of another account":  withKey(a.ctx, strangerKey.Secret),
	}
	for who, as := range callers {
		_, err = srv.sessions.GetCheckoutSession(as, &paymentspbv1.GetCheckoutSessionRequest{CheckoutSessionId: cs.Id})
		require.Equal(t, "NOT_FOUND", explain(t, err).reason, who)
		_, err = srv.sessions.CancelCheckoutSession(as, &paymentspbv1.CancelCheckoutSessionRequest{CheckoutSessionId: cs.Id})
		require.Equal(t, "NOT_FOUND", explain(t, err).reason, who)
		_, err = srv.links.GetPaymentLink(as, &paymentspbv1.GetPaymentLinkRequest{PaymentLinkId: link.Id})
		require.Equal(t, "NOT_FOUND", explain(t, err).reason, who)
		_, err = srv.domains.GetPaymentMethodDomain(as, &paymentspbv1.GetPaymentMethodDomainRequest{PaymentMethodDomainId: domain.Id})
		require.Equal(t, "NOT_FOUND", explain(t, err).reason, who)

		sessions, err := srv.sessions.ListCheckoutSessions(as, &paymentspbv1.ListCheckoutSessionsRequest{})
		require.NoError(t, err, who)
		require.Empty(t, sessions.CheckoutSessions, who)
		links, err := srv.links.ListPaymentLinks(as, &paymentspbv1.ListPaymentLinksRequest{})
		require.NoError(t, err, who)
		require.Empty(t, links.PaymentLinks, who)
		domains, err := srv.domains.ListPaymentMethodDomains(as, &paymentspbv1.ListPaymentMethodDomainsRequest{})
		require.NoError(t, err, who)
		require.Empty(t, domains.PaymentMethodDomains, who)
	}

	liveSettings, err := srv.settings.GetPaymentSettings(callers["a live key of the same account"], &paymentspbv1.GetPaymentSettingsRequest{})
	require.NoError(t, err)
	require.Equal(t, paymentspbv1.Environment_ENVIRONMENT_LIVE, liveSettings.Environment, "a live key reads only live settings")
	_, err = srv.settings.GetPaymentSettings(callers["a test key of another account"], &paymentspbv1.GetPaymentSettingsRequest{AccountId: a.accountID()})
	require.Equal(t, "API_KEY_ACCOUNT_MISMATCH", explain(t, err).reason)

	got, err := srv.sessions.GetCheckoutSession(own, &paymentspbv1.GetCheckoutSessionRequest{CheckoutSessionId: cs.Id})
	require.NoError(t, err)
	require.Equal(t, cs.State, got.State, "nothing above changed the session")
}
