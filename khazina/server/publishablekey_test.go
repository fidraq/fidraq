package server

import (
	"context"
	"encoding/base64"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	identitystore "github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/transport/checkout"
	checkoutpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/checkout/v1"
	developerpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
)

var publishableShape = regexp.MustCompile(`^pk_(test|live)_[0-9A-Za-z]{28}$`)

const (
	keyRequiredEnglish  = `The publishable key is missing. Pass it to Fidraq as the first argument, like Fidraq("pk_test_..."). It is on the API keys page of the dashboard.`
	keyInvalidEnglish   = "This publishable key does not belong to the account that made this checkout session, or it was copied wrong. Copy it again from the API keys page of the dashboard."
	keyInvalidArabic    = "هذا المفتاح العلني ليس مفتاح الحساب الذي أنشأ جلسة الدفع هذه، أو أنه نُسخ خطأً. انسخه مجددًا من صفحة مفاتيح API في لوحة التحكم."
	keyWrongModeEnglish = "The publishable key is in one mode and the checkout session is in the other. Use the test key (pk_test_) with test sessions and the live key (pk_live_) with live sessions."
	keyWrongModeArabic  = "المفتاح العلني في وضع وجلسة الدفع في الوضع الآخر. استخدم مفتاح الاختبار (pk_test_) مع جلسات الاختبار، والمفتاح الحي (pk_live_) مع الجلسات الحية."
	keyOnTheAPIEnglish  = "This is a publishable key. It only works in fidraq.js. Use your secret key here."
	keyOnTheAPIArabic   = "هذا مفتاح علني، ولا يعمل إلا في fidraq.js. استخدم مفتاحك السري هنا."
)

func (a *api) withPublishableKey(secret, key string, more map[string]string) context.Context {
	headers := a.customer(secret, more)
	delete(headers, checkout.PublishableKeyHeader)
	if key != "" {
		headers[checkout.PublishableKeyHeader] = key
	}
	return with(a.ctx, headers)
}

func (a *api) dashboardKey(as context.Context, env developerpbv1.Environment) (*developerpbv1.PublishableKey, error) {
	return a.server().keys.GetPublishableKey(as, &developerpbv1.GetPublishableKeyRequest{AccountId: a.accountID(), Environment: env})
}

func (a *api) liveSession() *paymentspbv1.CheckoutSession {
	a.t.Helper()
	a.seed.Gateway(a.account.ID, store.EnvironmentLive)
	cs, err := a.sessions.CreateCheckoutSession(a.asMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{
		AccountId:    a.accountID(),
		Environment:  paymentspbv1.Environment_LIVE,
		UiMode:       paymentspbv1.CheckoutSession_ELEMENTS,
		Amount:       "12.500",
		CurrencyCode: "BHD",
		Description:  "Order 2001",
		ReturnUrl:    "https://shop.example/thanks",
		Ttl:          durationpb.New(time.Hour),
	})
	require.NoError(a.t, err)
	return cs
}

func TestTheDashboardGivesThePublishableKeyThatOpensTheCheckout(t *testing.T) {
	a := newAPI(t, 100)
	test, err := a.dashboardKey(a.asMerchant(), developerpbv1.Environment_TEST)
	require.NoError(t, err)
	live, err := a.dashboardKey(a.asMerchant(), developerpbv1.Environment_LIVE)
	require.NoError(t, err)

	require.Regexp(t, publishableShape, test.Key)
	require.Regexp(t, publishableShape, live.Key)
	require.True(t, strings.HasPrefix(test.Key, "pk_test_"+strings.TrimPrefix(a.accountID(), "acct_")), "the key carries the account's id, so nothing is stored for it")
	require.True(t, strings.HasPrefix(live.Key, "pk_live_"+strings.TrimPrefix(a.accountID(), "acct_")))
	require.Equal(t, developerpbv1.Environment_TEST, test.Environment)
	require.Equal(t, developerpbv1.Environment_LIVE, live.Environment)
	again, err := a.dashboardKey(a.asMerchant(), developerpbv1.Environment_TEST)
	require.NoError(t, err)
	require.Equal(t, test.Key, again.Key, "the key never changes")

	cs := a.session()
	_, err = a.checkout.GetCheckout(a.withPublishableKey(cs.ClientSecret, test.Key, nil), &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: cs.Id})
	require.NoError(t, err, "the key the dashboard shows is the one the checkout takes")

	member := a.as(a.signIn("member@example.com"))
	a.join("member@example.com", a.account.OrganizationID, "member")
	_, err = a.dashboardKey(member, developerpbv1.Environment_TEST)
	require.Equal(t, "ROLE_NOT_ALLOWED", explain(t, err).reason, "the keys page is for owners and admins")
	_, err = a.dashboardKey(a.stranger(), developerpbv1.Environment_TEST)
	require.Equal(t, "NOT_FOUND", explain(t, err).reason, "another organization's account doesn't exist for you")
	_, err = a.dashboardKey(a.asMerchant(), developerpbv1.Environment_ENVIRONMENT_UNSPECIFIED)
	require.Equal(t, connect.CodeInvalidArgument, code(t, err))
}

func TestACheckoutCallNeedsThePublishableKeyOfItsSessionsAccountAndMode(t *testing.T) {
	a := newAPI(t, 1000)
	cs, liveCS := a.session(), a.liveSession()
	testKey, liveKey := a.publishableKey(identitystore.EnvironmentTest), a.publishableKey(identitystore.EnvironmentLive)
	other, _ := a.seed.AccountWithOwner()
	theirs, err := identity.EncodePublishableKey(identity.PublishableKey{AccountID: other.ID, Environment: identitystore.EnvironmentTest})
	require.NoError(t, err)
	get := func(session *paymentspbv1.CheckoutSession, key string, more map[string]string) error {
		_, err := a.checkout.GetCheckout(a.withPublishableKey(session.ClientSecret, key, more), &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: session.Id})
		return err
	}
	arabic := map[string]string{"Accept-Language": "ar"}

	require.NoError(t, get(cs, testKey, nil), "a test key opens a test session")
	require.NoError(t, get(liveCS, liveKey, nil), "a live key opens a live session")

	missing := explain(t, get(cs, "", nil))
	require.Equal(t, connect.CodeUnauthenticated, missing.code)
	require.Equal(t, "PUBLISHABLE_KEY_REQUIRED", missing.reason)
	require.Equal(t, keyRequiredEnglish, missing.localized)

	for name, key := range map[string]string{
		"one character mistyped":       testKey[:len(testKey)-1] + mistyped(testKey[len(testKey)-1]),
		"cut short":                    testKey[:len(testKey)-3],
		"the mode changed by hand":     strings.Replace(liveKey, "pk_live_", "pk_test_", 1),
		"the account id":               a.accountID(),
		"the client secret":            cs.ClientSecret,
		"a secret key":                 a.key(developerpbv1.Environment_TEST),
		"another account's key":        theirs,
		"two keys in one header value": testKey + ", " + testKey,
	} {
		got := explain(t, get(cs, key, nil))
		require.Equal(t, connect.CodeUnauthenticated, got.code, name)
		require.Equal(t, "PUBLISHABLE_KEY_INVALID", got.reason, name)
		require.Equal(t, keyInvalidEnglish, got.localized, name)
	}
	require.Equal(t, keyInvalidArabic, explain(t, get(cs, theirs, arabic)).localized)
	require.Equal(t, keyInvalidArabic, explain(t, get(cs, "pk_test_nonsense", arabic)).localized)

	for name, c := range map[string]struct {
		session *paymentspbv1.CheckoutSession
		key     string
	}{
		"a live key with a test session": {cs, liveKey},
		"a test key with a live session": {liveCS, testKey},
	} {
		got := explain(t, get(c.session, c.key, nil))
		require.Equal(t, connect.CodeUnauthenticated, got.code, name)
		require.Equal(t, "PUBLISHABLE_KEY_WRONG_MODE", got.reason, name)
		require.Equal(t, keyWrongModeEnglish, got.localized, name)
		require.Equal(t, keyWrongModeArabic, explain(t, get(c.session, c.key, arabic)).localized, name)
	}

	twice, info := withInfo(a.ctx, a.customer(cs.ClientSecret, nil))
	info.RequestHeader().Add(checkout.PublishableKeyHeader, testKey)
	_, err = a.checkout.GetCheckout(twice, &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: cs.Id})
	require.Equal(t, "PUBLISHABLE_KEY_INVALID", explain(t, err).reason, "the key sent twice is not one key")

	_, err = a.checkout.GetCheckout(with(a.ctx, map[string]string{"Authorization": "Bearer " + cs.Id, checkout.PublishableKeyHeader: liveKey}), &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: cs.Id})
	require.Equal(t, "SESSION_TOKEN_INVALID", explain(t, err).reason, "the client secret is checked first, so a key alone learns nothing about a session")
}

func mistyped(c byte) string {
	if c == 'x' {
		return "y"
	}
	return "x"
}

func TestNoCheckoutCallWorksWithTheWrongPublishableKey(t *testing.T) {
	a := newAPI(t, 1000)
	cs := a.session()
	a.fake.WillForToken("tok-3ds", gatewaytest.ChallengeThenApprove)
	attempt, err := a.checkout.CreateAttempt(a.asCustomer(cs.ClientSecret), attemptRequest(cs.PaymentIntent.Id, "tok-3ds"))
	require.NoError(t, err)
	attemptID, err := publicid.Decode(publicid.Attempt, attempt.Id)
	require.NoError(t, err)
	prepares, continues := a.fake.Prepares(), a.fake.Continues(attemptID)
	other, _ := a.seed.AccountWithOwner()
	theirs, err := identity.EncodePublishableKey(identity.PublishableKey{AccountID: other.ID, Environment: identitystore.EnvironmentTest})
	require.NoError(t, err)

	for key, want := range map[string]string{
		"":     "PUBLISHABLE_KEY_REQUIRED",
		theirs: "PUBLISHABLE_KEY_INVALID",
		a.publishableKey(identitystore.EnvironmentLive): "PUBLISHABLE_KEY_WRONG_MODE",
	} {
		ctx := a.withPublishableKey(cs.ClientSecret, key, nil)
		calls := map[string]func() error{
			"GetCheckout": func() error {
				_, err := a.checkout.GetCheckout(ctx, &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: cs.Id})
				return err
			},
			"PrepareMethod": func() error {
				_, err := a.checkout.PrepareMethod(ctx, &checkoutpbv1.PrepareMethodRequest{CheckoutSessionId: cs.Id, Method: checkoutpbv1.PaymentMethod_CARD})
				return err
			},
			"CreateAttempt": func() error {
				_, err := a.checkout.CreateAttempt(ctx, attemptRequest(cs.PaymentIntent.Id, "tok-second"))
				return err
			},
			"GetAttempt": func() error {
				_, err := a.checkout.GetAttempt(ctx, &checkoutpbv1.GetAttemptRequest{AttemptId: attempt.Id})
				return err
			},
			"ContinueAttempt": func() error {
				_, err := a.checkout.ContinueAttempt(ctx, &checkoutpbv1.ContinueAttemptRequest{AttemptId: attempt.Id})
				return err
			},
			"CancelAttempt": func() error {
				_, err := a.checkout.CancelAttempt(ctx, &checkoutpbv1.CancelAttemptRequest{AttemptId: attempt.Id})
				return err
			},
		}
		for name, call := range calls {
			got := explain(t, call())
			require.Equal(t, connect.CodeUnauthenticated, got.code, name)
			require.Equal(t, want, got.reason, name)
		}
	}
	require.Equal(t, prepares, a.fake.Prepares(), "a refused key never reaches the gateway")
	require.Equal(t, continues, a.fake.Continues(attemptID))
	still, err := a.checkout.GetAttempt(a.asCustomer(cs.ClientSecret), &checkoutpbv1.GetAttemptRequest{AttemptId: attempt.Id})
	require.NoError(t, err)
	require.Equal(t, attempt.State, still.State, "and the attempt is as it was")
}

func TestFidraqsOwnPagesOpenWithoutAKeyAndTheHostedPageCarriesItsOwn(t *testing.T) {
	a := newAPI(t, 100)
	hosted, embedded, elements := a.hostedSession(), a.embeddedSession(), a.session()

	page := a.visit(http.MethodGet, "/c/"+hosted.Id, nil, nil)
	require.Equal(t, http.StatusOK, page.status)
	require.Equal(t, a.publishableKey(identitystore.EnvironmentTest), page.data(t)["key"], "the hosted page is Fidraq's own, so the server writes the session's key into it")

	framed := a.visit(http.MethodGet, "/e/"+embedded.Id, nil, nil)
	require.Equal(t, http.StatusOK, framed.status)
	require.Nil(t, framed.data(t)["key"], "the embedded page takes the key the merchant gave fidraq.js, so a wrong one is caught")
	element := a.visit(http.MethodGet, "/c/"+elements.Id+"/element", nil, nil)
	require.Equal(t, http.StatusOK, element.status)
	require.NotContains(t, element.body, "pk_test_", "the element frame waits for the key from the parent")
}

func TestTheAPIRefusesAPublishableKeyAndSaysWhereItBelongs(t *testing.T) {
	a := newAPI(t, 1000)
	srv := a.server()
	for _, key := range []string{a.publishableKey(identitystore.EnvironmentTest), a.publishableKey(identitystore.EnvironmentLive), "pk_test_mistyped"} {
		_, err := srv.intents.ListPaymentIntents(withKey(a.ctx, key), &paymentspbv1.ListPaymentIntentsRequest{})
		got := explain(t, err)
		require.Equal(t, connect.CodeUnauthenticated, got.code)
		require.Equal(t, "PUBLISHABLE_KEY_NOT_ALLOWED", got.reason)
		require.Equal(t, "fidraq.com", got.domain)
		require.Equal(t, keyOnTheAPIEnglish, got.localized)

		over := a.rest(http.MethodGet, "/v1/paymentIntents", bearer(key), "")
		require.Equal(t, http.StatusUnauthorized, over.status)
		require.Equal(t, "PUBLISHABLE_KEY_NOT_ALLOWED", over.problem().reason)
		require.Equal(t, keyOnTheAPIEnglish, over.problem().localized)

		arabic := a.rest(http.MethodPost, "/v1/checkoutSessions", map[string]string{"Authorization": "Bearer " + key, "Accept-Language": "ar"}, restSession)
		require.Equal(t, http.StatusUnauthorized, arabic.status)
		require.Equal(t, "PUBLISHABLE_KEY_NOT_ALLOWED", arabic.problem().reason)
		require.Equal(t, keyOnTheAPIArabic, arabic.problem().localized)

		asUser := a.rest(http.MethodGet, "/v1/paymentIntents", map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(key+":"))}, "")
		require.Equal(t, "PUBLISHABLE_KEY_NOT_ALLOWED", asUser.problem().reason, "curl -u pk_test_…: gets the same answer")
	}
	listed, err := srv.intents.ListPaymentIntents(withKey(a.ctx, a.key(developerpbv1.Environment_TEST)), &paymentspbv1.ListPaymentIntentsRequest{})
	require.NoError(t, err, "a secret key still works")
	require.NotNil(t, listed)
}
