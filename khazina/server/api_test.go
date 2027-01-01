package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	workspacepbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1/workspacev1connect"

	"connectrpc.com/otelconnect"

	"golang.org/x/text/language"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/fidraq/fidraq/khazina/internal/clients/email"
	"github.com/fidraq/fidraq/khazina/internal/identity"
	identitystore "github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
	"github.com/fidraq/fidraq/khazina/internal/testutil/seed"
	"github.com/fidraq/fidraq/khazina/internal/transport/checkout"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/activityv1"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/authv1"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/developerv1"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/gatewayv1"
	"github.com/fidraq/fidraq/khazina/internal/transport/dashboard/workspacev1"
	"github.com/fidraq/fidraq/khazina/internal/transport/gatewayapi"
	"github.com/fidraq/fidraq/khazina/internal/transport/paymentsapi"
	checkoutpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/checkout/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/checkout/v1/checkoutv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/activity/v1/activityv1connect"
	authpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/auth/v1/authv1connect"
	gatewaypbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/gateway/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/gateway/v1/gatewayv1connect"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1/paymentsv1connect"
)

type fakeGateways struct{ fake *gatewaytest.Fake }

func (f fakeGateways) ClientAssets(store.Gateway) (gateway.ClientAssets, error) {
	return gateway.ClientAssets{Origins: []string{"https://gateway.fidraq.test"}, Scripts: []string{"https://gateway.fidraq.test/hosted-fields.js"}}, nil
}

func (f fakeGateways) Adapter(context.Context, store.Gateway) (gateway.Adapter, error) {
	return f.fake, nil
}

type api struct {
	deps     *dependencies
	t        *testing.T
	ctx      context.Context
	q        *store.Queries
	db       store.DBTX
	seed     *seed.Seed
	fake     *gatewaytest.Fake
	account  identitystore.Account
	user     identitystore.User
	gateway  store.Gateway
	login    string
	checkout checkoutv1connect.CheckoutServiceClient
	public   paymentsv1connect.PaymentIntentServiceClient
	intents  paymentsv1connect.PaymentIntentServiceClient
	sessions paymentsv1connect.CheckoutSessionServiceClient
	links    paymentsv1connect.PaymentLinkServiceClient
	domains  paymentsv1connect.PaymentMethodDomainServiceClient
	gateways gatewayv1connect.GatewayServiceClient
	requests gatewayv1connect.GatewayRequestServiceClient
	activity activityv1connect.ActivityServiceClient
	auth     authv1connect.AuthServiceClient
	work     workspacev1connect.WorkspaceServiceClient
	mail     *mailbox
	url      string
}

type mailbox struct {
	mu   sync.Mutex
	sent []email.Template
}

func (m *mailbox) Send(_ context.Context, _ string, e email.Template) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, e)
	return nil
}

func (m *mailbox) last(t *testing.T) email.Template {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	require.NotEmpty(t, m.sent)
	return m.sent[len(m.sent)-1]
}

func newAPI(t *testing.T, perMinute int) *api {
	t.Helper()
	return newAPIOn(t, testutil.SetupIsolatedDB(t), perMinute)
}

func newAPIOn(t *testing.T, db testutil.TestDB, perMinute int) *api {
	t.Helper()
	fake := gatewaytest.New()
	a := buildOn(t, db, perMinute, payments.WithResolver(fakeGateways{fake}))
	a.fake = fake
	a.gateway = a.seed.Gateway(a.account.ID, store.EnvironmentTest)
	return a
}

func build(t *testing.T, perMinute int, options ...payments.Option) *api {
	t.Helper()
	return buildOn(t, testutil.SetupIsolatedDB(t), perMinute, options...)
}

func buildOn(t *testing.T, db testutil.TestDB, perMinute int, options ...payments.Option) *api {
	t.Helper()
	q := store.New(db.Pool)
	s := seed.New(t, db.Pool)
	account, user := s.AccountWithOwner()

	secret := make([]byte, 32)
	_, err := rand.Read(secret)
	require.NoError(t, err)
	adapters, err := payments.NewAdapters(payments.AdaptersConfig{EncryptionKey: secret, RequestLog: payments.NewRequestLog(q), APIURL: "https://api.fidraq.test"})
	require.NoError(t, err)
	pay, err := payments.New(db.Pool, identity.NewAccounts(db.Pool), testutil.Jobs(t, db.Pool), adapters, payments.Config{CheckoutURL: "https://checkout.fidraq.test", ClientSecretKey: bytes.Repeat([]byte{7}, 32), Events: paymentsapi.EventRenderer{}}, options...)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pay.Close()) })
	mail := &mailbox{}
	id := identity.New(db.Pool, mail, email.NewTemplates())

	limits := checkout.NewLimits(perMinute, time.Now)
	checkoutPages, err := checkout.NewPages(checkout.PagesConfig{
		Sessions: pay.Sessions, Intents: pay.Intents, Links: pay.Links, Limits: limits,
		LinkOpensPerMinute: perMinute, CheckoutURL: "https://checkout.fidraq.test", DashboardURL: "https://dashboard.fidraq.test/", Now: time.Now,
		Lookup: func(lang language.Tag, key string, found bool) {
			if !found {
				t.Errorf("a %s page asked for the text %q, which its copy does not have", lang, key)
			}
		},
	})
	require.NoError(t, err)
	rpcTracing, err := otelconnect.NewServerInterceptor()
	require.NoError(t, err)
	deps := &dependencies{
		dbPool:         db.Pool,
		httpsOnly:      true,
		trustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")},
		dashboard: dashboard.Handlers{
			Auth:      authv1.New(id.Auth, 1000, time.Now),
			Workspace: workspacev1.New(id.Organizations),
			Gateway:   gatewayv1.New(pay.Gateways),
			Requests:  gatewayv1.NewRequests(pay.Intents),
			Activity:  activityv1.New(pay.Activity),
			Developer: developerv1.New(id.APIKeys),
			Webhooks:  developerv1.NewWebhooks(pay.Webhooks),
			Sessions:  dashboard.NewSessionInterceptor(id.Auth, dashboardOrigin),
		},
		payments:       pay,
		checkoutLimits: limits,
		checkoutPages:  checkoutPages,
		rpcTracing:     rpcTracing,
	}
	deps.gatewayNotices, err = gatewayapi.New(rpcTracing, pay.Notices, gatewayapi.NewLimits(time.Now))
	require.NoError(t, err)
	deps.paymentsAPI, err = paymentsapi.New(rpcTracing, servicesOf(pay), paymentsapi.Keys(id.APIKeys, paymentsapi.NewKeyLimits(perMinute, perMinute, time.Now)))
	require.NoError(t, err)
	srv := httptest.NewServer(BuildRouter(deps))
	t.Cleanup(srv.Close)

	client := connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL))
	dash := connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL+dashboardAPIPath))
	a := &api{
		deps: deps, t: t, ctx: context.Background(), q: q, db: db.Pool, seed: s, account: account, user: user,
		checkout: checkoutv1connect.NewCheckoutServiceClient(client),
		public:   paymentsv1connect.NewPaymentIntentServiceClient(restClient(t, srv.Client(), srv.URL)),
		intents:  paymentsv1connect.NewPaymentIntentServiceClient(dash),
		sessions: paymentsv1connect.NewCheckoutSessionServiceClient(dash),
		links:    paymentsv1connect.NewPaymentLinkServiceClient(dash),
		domains:  paymentsv1connect.NewPaymentMethodDomainServiceClient(dash),
		gateways: gatewayv1connect.NewGatewayServiceClient(dash),
		requests: gatewayv1connect.NewGatewayRequestServiceClient(dash),
		activity: activityv1connect.NewActivityServiceClient(dash),
		auth:     authv1connect.NewAuthServiceClient(dash),
		work:     workspacev1connect.NewWorkspaceServiceClient(dash),
		mail:     mail,
		url:      srv.URL,
	}
	a.login = a.signIn(user.Email)
	return a
}

const dashboardOrigin = "https://dashboard.fidraq.test"

func (a *api) signIn(address string) string {
	a.t.Helper()
	ctx, started := withInfo(a.ctx, nil)
	_, err := a.auth.StartEmailSignIn(ctx, &authpbv1.StartEmailSignInRequest{Email: address})
	require.NoError(a.t, err)
	browser := cookieIn(a.t, started.ResponseHeader().Values("Set-Cookie"), dashboard.SignInCookie)
	sent := a.mail.last(a.t)
	ctx, verified := withInfo(a.ctx, map[string]string{"Cookie": dashboard.SignInCookie + "=" + browser})
	_, err = a.auth.VerifyEmailCode(ctx, &authpbv1.VerifyEmailCodeRequest{Code: codeIn(sent)})
	require.NoError(a.t, err)
	return cookieIn(a.t, verified.ResponseHeader().Values("Set-Cookie"), dashboard.SessionCookie)
}

func (a *api) as(session string) context.Context {
	return with(a.ctx, map[string]string{"Cookie": dashboard.SessionCookie + "=" + session})
}

func codeIn(sent email.Template) string {
	return sent.Subject[len(sent.Subject)-6:]
}

func cookieIn(t *testing.T, setCookies []string, name string) string {
	t.Helper()
	for _, c := range (&http.Response{Header: http.Header{"Set-Cookie": setCookies}}).Cookies() {
		if c.Name == name && c.MaxAge >= 0 {
			return c.Value
		}
	}
	require.FailNow(t, "no cookie in the response", name)
	return ""
}

func with(ctx context.Context, headers map[string]string) context.Context {
	ctx, _ = withInfo(ctx, headers)
	return ctx
}

func withInfo(ctx context.Context, headers map[string]string) (context.Context, *connect.CallInfo) {
	ctx, info := connect.NewClientContext(ctx)
	for k, v := range headers {
		info.RequestHeader().Set(k, v)
	}
	return ctx, info
}

func (a *api) asMerchant() context.Context {
	return a.as(a.login)
}

func (a *api) publishableKey(env identitystore.Environment) string {
	a.t.Helper()
	key, err := identity.EncodePublishableKey(identity.PublishableKey{AccountID: a.account.ID, Environment: env})
	require.NoError(a.t, err)
	return key
}

func (a *api) customer(secret string, more map[string]string) map[string]string {
	headers := map[string]string{"Authorization": "Bearer " + secret, checkout.PublishableKeyHeader: a.publishableKey(identitystore.EnvironmentTest), "X-Forwarded-For": "212.26.0.1", "User-Agent": "Mozilla/5.0 (test)"}
	maps.Copy(headers, more)
	return headers
}

func (a *api) asCustomer(secret string) context.Context {
	return with(a.ctx, a.customer(secret, nil))
}

func (a *api) asArabicMerchant() context.Context {
	return with(a.ctx, map[string]string{"Cookie": dashboard.SessionCookie + "=" + a.login, "Accept-Language": "ar-SA,ar;q=0.9,en;q=0.5"})
}

func (a *api) asArabicCustomer(secret string) context.Context {
	return with(a.ctx, a.customer(secret, map[string]string{"Accept-Language": "ar"}))
}

type apiError struct {
	code       connect.Code
	message    string
	reason     string
	domain     string
	metadata   map[string]string
	locale     string
	localized  string
	violations []*errdetails.BadRequest_FieldViolation
}

func explain(t *testing.T, err error) apiError {
	t.Helper()
	var cerr *connect.Error
	require.True(t, errors.As(err, &cerr), "not a connect error: %v", err)
	out := apiError{code: cerr.Code(), message: cerr.Message()}
	for _, d := range cerr.Details() {
		detail, derr := connectproto.UnmarshalErrorDetail(d)
		require.NoError(t, derr)
		switch v := detail.(type) {
		case *errdetails.ErrorInfo:
			out.reason, out.domain, out.metadata = v.GetReason(), v.GetDomain(), v.GetMetadata()
		case *errdetails.LocalizedMessage:
			out.locale, out.localized = v.GetLocale(), v.GetMessage()
		case *errdetails.BadRequest:
			out.violations = v.GetFieldViolations()
		}
	}
	require.Equal(t, "fidraq.com", out.domain, "every API error names its domain")
	return out
}

func (a *api) session() *paymentspbv1.CheckoutSession {
	a.t.Helper()
	return a.sessionIn(paymentspbv1.CheckoutSession_ELEMENTS, "https://shop.example/thanks")
}

func (a *api) hostedSession() *paymentspbv1.CheckoutSession {
	a.t.Helper()
	return a.sessionIn(paymentspbv1.CheckoutSession_HOSTED_PAGE, "")
}

func (a *api) sessionIn(mode paymentspbv1.CheckoutSession_UiMode, returnURL string) *paymentspbv1.CheckoutSession {
	a.t.Helper()
	res, err := a.sessions.CreateCheckoutSession(a.asMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{
		AccountId:    a.accountID(),
		Environment:  paymentspbv1.Environment_TEST,
		UiMode:       mode,
		Amount:       "12.500",
		CurrencyCode: "BHD",
		Description:  "Order 1001",
		ReturnUrl:    returnURL,
		Ttl:          durationpb.New(time.Hour),
	})
	require.NoError(a.t, err)
	return res
}

func attemptRequest(intentID, token string) *checkoutpbv1.CreateAttemptRequest {
	return &checkoutpbv1.CreateAttemptRequest{
		PaymentIntentId: intentID,
		IdempotencyKey:  uuid.NewString(),
		Browser:         &checkoutpbv1.BrowserDetails{AcceptHeader: "text/html", LanguageCode: "en", ScreenWidth: 390, ScreenHeight: 844, ColorDepth: 24, TimeZoneOffset: -180},
		Method:          &checkoutpbv1.CreateAttemptRequest_Card{Card: &checkoutpbv1.CardInput{Source: &checkoutpbv1.CardInput_Token{Token: token}}},
		CustomerDetails: &checkoutpbv1.CustomerDetails{Name: "Saleh Al-Rundi", Email: "abualbaqa.alrundi@example.com"},
	}
}

func code(t *testing.T, err error) connect.Code {
	t.Helper()
	var cerr *connect.Error
	require.True(t, errors.As(err, &cerr), "not a connect error: %v", err)
	return cerr.Code()
}

func TestAPaymentThroughTheAPI(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.session()
	require.True(t, strings.HasPrefix(cs.Id, "cs_"))
	require.True(t, strings.HasPrefix(cs.ClientSecret, cs.Id+"_secret_"))
	require.Empty(t, cs.Url, "an elements session has no Fidraq page")
	require.Equal(t, paymentspbv1.CheckoutSession_ELEMENTS, cs.UiMode)
	require.Equal(t, "https://shop.example/thanks", cs.ReturnUrl)
	hosted := a.hostedSession()
	require.Equal(t, "https://checkout.fidraq.test/c/"+hosted.Id, hosted.Url)
	require.Empty(t, hosted.ClientSecret, "a hosted session's page holds its secret; the API never hands it out")
	require.Equal(t, "12.500", cs.PaymentIntent.Amount)

	view, err := a.checkout.GetCheckout(a.asCustomer(cs.ClientSecret), &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: cs.Id})
	require.NoError(t, err)
	require.Equal(t, "Test Account", view.MerchantDisplayName)
	require.Equal(t, []checkoutpbv1.PaymentMethod{checkoutpbv1.PaymentMethod_CARD}, view.Methods)

	prepared, err := a.checkout.PrepareMethod(a.asCustomer(cs.ClientSecret), &checkoutpbv1.PrepareMethodRequest{CheckoutSessionId: cs.Id, Method: checkoutpbv1.PaymentMethod_CARD})
	require.NoError(t, err)
	require.Equal(t, "https://fake.gateway.test/hosted-fields.js", prepared.GetCard().GetMpgsHostedSession().GetScriptUrl())

	a.fake.WillForToken("tok-challenge", gatewaytest.ChallengeThenApprove)
	created, err := a.checkout.CreateAttempt(a.asCustomer(cs.ClientSecret), attemptRequest(cs.PaymentIntent.Id, "tok-challenge"))
	require.NoError(t, err)
	attempt := created
	require.Equal(t, checkoutpbv1.Attempt_REQUIRES_ACTION, attempt.State)
	require.NotNil(t, attempt.NextAction.GetFormPost())
	require.Equal(t, "4242", attempt.PaymentMethodDetails.GetCard().Last4)

	attemptID, err := publicid.Decode(publicid.Attempt, attempt.Id)
	require.NoError(t, err)
	row, err := a.q.GetPaymentAttempt(a.ctx, attemptID)
	require.NoError(t, err)
	require.Equal(t, "212.26.0.1", row.PayerIP.String())
	require.Equal(t, "Mozilla/5.0 (test)", row.PayerUserAgent)

	polled, err := a.checkout.GetAttempt(a.asCustomer(cs.ClientSecret), &checkoutpbv1.GetAttemptRequest{AttemptId: attempt.Id})
	require.NoError(t, err)
	require.Equal(t, checkoutpbv1.Attempt_REQUIRES_ACTION, polled.State)
	paid, err := a.checkout.ContinueAttempt(a.asCustomer(cs.ClientSecret), &checkoutpbv1.ContinueAttemptRequest{AttemptId: attempt.Id})
	require.NoError(t, err)
	require.Equal(t, checkoutpbv1.Attempt_SUCCEEDED, paid.State)

	intent, err := a.intents.GetPaymentIntent(a.asMerchant(), &paymentspbv1.GetPaymentIntentRequest{PaymentIntentId: cs.PaymentIntent.Id})
	require.NoError(t, err)
	require.Equal(t, paymentspbv1.PaymentIntent_SUCCEEDED, intent.State)
	require.Equal(t, "abualbaqa.alrundi@example.com", intent.CustomerDetails.Email)
	require.NotNil(t, intent.SucceedTime)

	attempts, err := a.intents.ListAttempts(a.asMerchant(), &paymentspbv1.ListAttemptsRequest{PaymentIntentId: cs.PaymentIntent.Id})
	require.NoError(t, err)
	require.Len(t, attempts.Attempts, 1)
	require.Equal(t, paymentspbv1.Attempt_CARD, attempts.Attempts[0].Method)
	require.Equal(t, paymentspbv1.Authentication_AUTHENTICATED, attempts.Attempts[0].Authentication.Result)

	session, err := a.sessions.GetCheckoutSession(a.asMerchant(), &paymentspbv1.GetCheckoutSessionRequest{CheckoutSessionId: cs.Id})
	require.NoError(t, err)
	require.Equal(t, paymentspbv1.CheckoutSession_COMPLETE, session.State)
}

func TestEachAPIAcceptsOnlyItsOwnCredential(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.session()
	other := a.session()
	none := a.ctx
	sessionOnCheckout := a.asMerchant()
	sessionOnPayments := a.asCustomer(cs.ClientSecret)

	_, err := a.checkout.GetCheckout(none, &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: cs.Id})
	require.Equal(t, connect.CodeUnauthenticated, code(t, err))
	_, err = a.checkout.GetCheckout(sessionOnCheckout, &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: cs.Id})
	require.Equal(t, connect.CodeUnauthenticated, code(t, err))
	_, err = a.checkout.GetCheckout(with(a.ctx, map[string]string{"Authorization": "Bearer cs_" + strings.Repeat("z", 22)}), &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: cs.Id})
	require.Equal(t, connect.CodeUnauthenticated, code(t, err))
	_, err = a.checkout.GetCheckout(a.asCustomer(other.ClientSecret), &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: cs.Id})
	require.Equal(t, connect.CodeNotFound, code(t, err))
	_, err = a.checkout.GetAttempt(a.asCustomer(cs.ClientSecret), &checkoutpbv1.GetAttemptRequest{AttemptId: publicid.Encode(publicid.Attempt, uuid.New())})
	require.Equal(t, connect.CodeNotFound, code(t, err))

	_, err = a.intents.GetPaymentIntent(none, &paymentspbv1.GetPaymentIntentRequest{PaymentIntentId: cs.PaymentIntent.Id})
	require.Equal(t, connect.CodeUnauthenticated, code(t, err))
	_, err = a.intents.GetPaymentIntent(sessionOnPayments, &paymentspbv1.GetPaymentIntentRequest{PaymentIntentId: cs.PaymentIntent.Id})
	require.Equal(t, connect.CodeUnauthenticated, code(t, err))
	_, err = a.gateways.ListGateways(sessionOnPayments, &gatewaypbv1.ListGatewaysRequest{AccountId: a.accountID(), Environment: gatewaypbv1.Environment_TEST})
	require.Equal(t, connect.CodeUnauthenticated, code(t, err))

	forged := a.as("made-up-session")
	_, err = a.intents.GetPaymentIntent(forged, &paymentspbv1.GetPaymentIntentRequest{PaymentIntentId: cs.PaymentIntent.Id})
	require.Equal(t, connect.CodeUnauthenticated, code(t, err), "a session the server never made")

	_, err = a.public.GetPaymentIntent(a.asMerchant(), &paymentspbv1.GetPaymentIntentRequest{PaymentIntentId: cs.PaymentIntent.Id})
	require.Equal(t, "API_KEY_REQUIRED", explain(t, err).reason, "the public API never takes a dashboard session")
	_, err = a.public.GetPaymentIntent(with(a.ctx, map[string]string{"Authorization": "Bearer " + a.login}), &paymentspbv1.GetPaymentIntentRequest{PaymentIntentId: cs.PaymentIntent.Id})
	require.Equal(t, "API_KEY_REQUIRED", explain(t, err).reason, "nor its secret as a bearer token")

	asStranger := a.stranger()
	_, err = a.intents.GetPaymentIntent(asStranger, &paymentspbv1.GetPaymentIntentRequest{PaymentIntentId: cs.PaymentIntent.Id})
	require.Equal(t, connect.CodeNotFound, code(t, err), "a real login of another account")
	_, err = a.sessions.CancelCheckoutSession(asStranger, &paymentspbv1.CancelCheckoutSessionRequest{CheckoutSessionId: cs.Id})
	require.Equal(t, connect.CodeNotFound, code(t, err))
	_, err = a.gateways.GetGateway(asStranger, &gatewaypbv1.GetGatewayRequest{GatewayId: publicid.Encode(publicid.Gateway, a.gateway.ID)})
	require.Equal(t, connect.CodeNotFound, code(t, err))
	listed, err := a.intents.ListPaymentIntents(asStranger, &paymentspbv1.ListPaymentIntentsRequest{AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST})
	require.NoError(t, err)
	require.Empty(t, listed.PaymentIntents, "another account's list is empty, never an error that confirms the account exists")
}

func TestErrorsSayWhatWentWrongWithoutLeakingInternals(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.session()

	_, err := a.sessions.CreateCheckoutSession(a.asMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, Amount: "1e9", CurrencyCode: "BHD",
	})
	got := explain(t, err)
	require.Equal(t, connect.CodeInvalidArgument, got.code)
	require.Equal(t, "AMOUNT_NOT_DECIMAL", got.reason)
	require.Equal(t, "The amount must be a plain decimal like 12.500.", got.message)
	require.Equal(t, "en", got.locale)

	_, err = a.sessions.CreateCheckoutSession(a.asArabicMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, Amount: "1.2345", CurrencyCode: "BHD",
	})
	got = explain(t, err)
	require.Equal(t, "AMOUNT_TOO_PRECISE", got.reason)
	require.Equal(t, map[string]string{"currency": "BHD"}, got.metadata)
	require.Equal(t, "The amount has more decimals than BHD allows.", got.message, "the developer message stays English")
	require.Equal(t, "ar", got.locale)
	require.Equal(t, "في المبلغ منازل عشرية أكثر مما تسمح به BHD.", got.localized)

	_, err = a.checkout.CreateAttempt(a.asArabicCustomer(cs.ClientSecret), attemptRequest(cs.PaymentIntent.Id, gatewaytest.InvalidToken))
	got = explain(t, err)
	require.Equal(t, connect.CodeInvalidArgument, got.code)
	require.Equal(t, "CARD_TOKEN_REFUSED", got.reason)
	require.Equal(t, "رُفض رمز نموذج البطاقة. أدخل بيانات البطاقة مرة أخرى.", got.localized, "the gateway's own words stay in the logs")

	_, err = a.sessions.CreateCheckoutSession(a.asArabicMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{AccountId: "nope", Environment: paymentspbv1.Environment_TEST})
	got = explain(t, err)
	require.Equal(t, connect.CodeInvalidArgument, got.code)
	require.Equal(t, "FIELD_PATTERN", got.reason)
	require.Len(t, got.violations, 1)
	require.Equal(t, "account_id", got.violations[0].GetField())
	require.Equal(t, "FIELD_PATTERN", got.violations[0].GetReason())
	require.Equal(t, "account_id is not in the expected format.", got.violations[0].GetDescription())
	require.Equal(t, "صيغة account_id غير صحيحة.", got.violations[0].GetLocalizedMessage().GetMessage())

	a.fake.WillForToken("tok-challenge", gatewaytest.ChallengeThenApprove)
	first, err := a.checkout.CreateAttempt(a.asCustomer(cs.ClientSecret), attemptRequest(cs.PaymentIntent.Id, "tok-challenge"))
	require.NoError(t, err)

	a.fake.WillForToken("tok-second", gatewaytest.Approve)
	_, err = a.checkout.CreateAttempt(a.asCustomer(cs.ClientSecret), attemptRequest(cs.PaymentIntent.Id, "tok-second"))
	got = explain(t, err)
	require.Equal(t, connect.CodeFailedPrecondition, got.code)
	require.Equal(t, "ATTEMPT_IN_PROGRESS", got.reason)
	var cerr *connect.Error
	require.ErrorAs(t, err, &cerr)
	var active *checkoutpbv1.ActiveAttempt
	for _, d := range cerr.Details() {
		detail, derr := connectproto.UnmarshalErrorDetail(d)
		require.NoError(t, derr)
		if v, ok := detail.(*checkoutpbv1.ActiveAttempt); ok {
			active = v
		}
	}
	require.NotNil(t, active, "the open attempt comes back so the page can resume it")
	require.Equal(t, first.Id, active.Attempt.Id)

	reused := attemptRequest(cs.PaymentIntent.Id, "tok-challenge")
	reused.IdempotencyKey = "6f1c3a52-6a0e-4c35-9a59-2d1f0b7e8c41"
	reused.TakeoverAttemptId = &first.Id
	a.fake.WillForToken("tok-challenge", gatewaytest.ChallengeThenApprove)
	_, err = a.checkout.CreateAttempt(a.asCustomer(cs.ClientSecret), reused)
	require.NoError(t, err)
	reused.CustomerDetails = &checkoutpbv1.CustomerDetails{Email: "someone@example.com"}
	_, err = a.checkout.CreateAttempt(a.asCustomer(cs.ClientSecret), reused)
	require.Equal(t, connect.CodeAlreadyExists, code(t, err))

	_, err = a.sessions.CancelCheckoutSession(a.asMerchant(), &paymentspbv1.CancelCheckoutSessionRequest{CheckoutSessionId: cs.Id})
	require.NoError(t, err)
	_, err = a.checkout.PrepareMethod(a.asCustomer(cs.ClientSecret), &checkoutpbv1.PrepareMethodRequest{CheckoutSessionId: cs.Id, Method: checkoutpbv1.PaymentMethod_CARD})
	got = explain(t, err)
	require.Equal(t, connect.CodeFailedPrecondition, got.code)
	require.Equal(t, "SESSION_CANCELED", got.reason)
	require.Equal(t, "This checkout was canceled.", got.message)

	_, err = a.checkout.GetCheckout(a.asCustomer(cs.ClientSecret), &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: "cs_short"})
	require.Equal(t, connect.CodeInvalidArgument, code(t, err))
}

func TestTheCheckoutIsRateLimited(t *testing.T) {
	a := newAPI(t, 2)
	cs := a.session()
	other := a.session()
	prepare := func(ctx context.Context, id string) error {
		_, err := a.checkout.PrepareMethod(ctx, &checkoutpbv1.PrepareMethodRequest{CheckoutSessionId: id, Method: checkoutpbv1.PaymentMethod_CARD})
		return err
	}
	fromIP := func(secret, ip string) context.Context {
		return with(a.ctx, a.customer(secret, map[string]string{"X-Forwarded-For": ip}))
	}

	require.NoError(t, prepare(fromIP(cs.ClientSecret, "212.26.0.1"), cs.Id))
	require.NoError(t, prepare(fromIP(cs.ClientSecret, "212.26.0.2"), cs.Id))
	require.Equal(t, connect.CodeResourceExhausted, code(t, prepare(fromIP(cs.ClientSecret, "212.26.0.3"), cs.Id)), "a third call on one session")

	require.NoError(t, prepare(fromIP(other.ClientSecret, "212.26.0.1"), other.Id))
	require.Equal(t, connect.CodeResourceExhausted, code(t, prepare(fromIP(other.ClientSecret, "212.26.0.1"), other.Id)), "a third call from one IP")

	for range 3 {
		_, err := a.checkout.GetAttempt(fromIP(cs.ClientSecret, "212.26.0.1"), &checkoutpbv1.GetAttemptRequest{AttemptId: publicid.Encode(publicid.Attempt, uuid.New())})
		require.Equal(t, connect.CodeNotFound, code(t, err), "polling an attempt is not limited")
	}
}

func TestEveryCostlyCheckoutCallIsLimited(t *testing.T) {
	a := newAPI(t, 2)
	calls := map[string]func(ctx context.Context, cs *paymentspbv1.CheckoutSession) error{
		"GetCheckout": func(ctx context.Context, cs *paymentspbv1.CheckoutSession) error {
			_, err := a.checkout.GetCheckout(ctx, &checkoutpbv1.GetCheckoutRequest{CheckoutSessionId: cs.Id})
			return err
		},
		"PrepareMethod": func(ctx context.Context, cs *paymentspbv1.CheckoutSession) error {
			_, err := a.checkout.PrepareMethod(ctx, &checkoutpbv1.PrepareMethodRequest{CheckoutSessionId: cs.Id, Method: checkoutpbv1.PaymentMethod_CARD})
			return err
		},
		"CreateAttempt": func(ctx context.Context, cs *paymentspbv1.CheckoutSession) error {
			_, err := a.checkout.CreateAttempt(ctx, attemptRequest(cs.PaymentIntent.Id, gatewaytest.InvalidToken))
			return err
		},
		"ContinueAttempt": func(ctx context.Context, cs *paymentspbv1.CheckoutSession) error {
			_, err := a.checkout.ContinueAttempt(ctx, &checkoutpbv1.ContinueAttemptRequest{AttemptId: publicid.Encode(publicid.Attempt, uuid.New())})
			return err
		},
	}
	n := 0
	for name, call := range calls {
		n++
		cs := a.session()
		ctx := with(a.ctx, a.customer(cs.ClientSecret, map[string]string{"X-Forwarded-For": fmt.Sprintf("212.26.1.%d", n)}))
		for range 2 {
			require.NotEqual(t, connect.CodeResourceExhausted, codeOrOK(call(ctx, cs)), name)
		}
		require.Equal(t, connect.CodeResourceExhausted, code(t, call(ctx, cs)), name)
	}
}

func codeOrOK(err error) connect.Code {
	var cerr *connect.Error
	if errors.As(err, &cerr) {
		return cerr.Code()
	}
	return 0
}

func TestListsPageWithTokens(t *testing.T) {
	a := newAPI(t, 30)
	made := map[string]bool{}
	for range 3 {
		made[a.session().PaymentIntent.Id] = true
	}

	seen := map[string]bool{}
	var order []time.Time
	token := ""
	for {
		res, err := a.intents.ListPaymentIntents(a.asMerchant(), &paymentspbv1.ListPaymentIntentsRequest{
			AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, PageSize: 2, PageToken: token,
		})
		require.NoError(t, err)
		for _, p := range res.PaymentIntents {
			require.False(t, seen[p.Id], "no intent shows on two pages")
			seen[p.Id] = true
			order = append(order, p.CreateTime.AsTime())
		}
		if res.NextPageToken == "" {
			break
		}
		token = res.NextPageToken
	}
	require.Equal(t, made, seen)
	require.True(t, slices.IsSortedFunc(order, func(x, y time.Time) int { return y.Compare(x) }), "newest first across pages")

	all, err := a.intents.ListPaymentIntents(a.asMerchant(), &paymentspbv1.ListPaymentIntentsRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST,
	})
	require.NoError(t, err)
	require.Len(t, all.PaymentIntents, 3, "no page size means the default of 25")
	for _, size := range []int32{-1, 101} {
		_, err := a.intents.ListPaymentIntents(a.asMerchant(), &paymentspbv1.ListPaymentIntentsRequest{
			AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, PageSize: size,
		})
		require.Equal(t, "PAGE_SIZE_OUT_OF_RANGE", explain(t, err).reason, "page size %d", size)
	}

	_, err = a.intents.ListPaymentIntents(a.asMerchant(), &paymentspbv1.ListPaymentIntentsRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, PageToken: "not-a-token",
	})
	require.Equal(t, connect.CodeInvalidArgument, code(t, err))
}

func TestLinksAndGatewaysThroughTheAPI(t *testing.T) {
	a := newAPI(t, 30)
	created, err := a.links.CreatePaymentLink(a.asMerchant(), &paymentspbv1.CreatePaymentLinkRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, Amount: "5.000", CurrencyCode: "BHD", Description: "Gym month",
	})
	require.NoError(t, err)
	link := created
	require.Equal(t, "https://checkout.fidraq.test/l/"+link.Id, link.Url)
	require.True(t, link.GetActive())

	updated, err := a.links.UpdatePaymentLink(a.asMerchant(), &paymentspbv1.UpdatePaymentLinkRequest{
		PaymentLinkId: link.Id, PaymentLink: &paymentspbv1.PaymentLink{Active: proto.Bool(false)}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"active"}},
	})
	require.NoError(t, err)
	require.False(t, updated.GetActive(), "a mask sends false, which the message alone cannot")
	_, err = a.links.UpdatePaymentLink(a.asMerchant(), &paymentspbv1.UpdatePaymentLinkRequest{PaymentLinkId: link.Id, PaymentLink: &paymentspbv1.PaymentLink{}})
	require.Equal(t, "NOTHING_TO_UPDATE", explain(t, err).reason, "without a mask only set fields change, and none is set")

	listed, err := a.gateways.ListGateways(a.asMerchant(), &gatewaypbv1.ListGatewaysRequest{AccountId: a.accountID(), Environment: gatewaypbv1.Environment_TEST})
	require.NoError(t, err)
	require.Len(t, listed.Gateways, 1)
	g := listed.Gateways[0]
	require.Equal(t, publicid.Encode(publicid.Gateway, a.gateway.ID), g.Id)
	require.Equal(t, []string{"BHD"}, g.RoutedCurrencyCodes)
	require.Equal(t, []string{"BHD"}, g.Capabilities.CurrencyCodes)

	_, err = a.gateways.UpdateGateway(a.asMerchant(), &gatewaypbv1.UpdateGatewayRequest{GatewayId: g.Id, Gateway: &gatewaypbv1.Gateway{}})
	require.Equal(t, "NOTHING_TO_UPDATE", explain(t, err).reason, "gateways and links agree when nothing is set")
	renamed, err := a.gateways.UpdateGateway(a.asMerchant(), &gatewaypbv1.UpdateGatewayRequest{GatewayId: g.Id, Gateway: &gatewaypbv1.Gateway{DisplayName: "Credimax main"}})
	require.NoError(t, err)
	require.Equal(t, "Credimax main", renamed.DisplayName)
	_, err = a.gateways.UpdateGateway(a.asMerchant(), &gatewaypbv1.UpdateGatewayRequest{
		GatewayId: g.Id, Gateway: &gatewaypbv1.Gateway{}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"host"}},
	})
	require.Equal(t, "UPDATE_MASK_INVALID", explain(t, err).reason)

	off, err := a.gateways.DeactivateGateway(a.asMerchant(), &gatewaypbv1.DeactivateGatewayRequest{GatewayId: g.Id})
	require.NoError(t, err)
	require.Empty(t, off.RoutedCurrencyCodes)
	_, err = a.sessions.CreateCheckoutSession(a.asMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, Amount: "1.000", CurrencyCode: "BHD",
	})
	require.Equal(t, connect.CodeFailedPrecondition, code(t, err))

	_, err = a.gateways.CreateGateway(a.asMerchant(), &gatewaypbv1.CreateGatewayRequest{
		AccountId: a.accountID(), Environment: gatewaypbv1.Environment_TEST, DisplayName: "Elsewhere",
		Credentials: &gatewaypbv1.CreateGatewayRequest_Mpgs{Mpgs: &gatewaypbv1.MpgsCredentials{Host: "evil.example.com", MerchantId: "TEST1", Password: "p"}},
	})
	var cerr *connect.Error
	require.ErrorAs(t, err, &cerr)
	require.Equal(t, connect.CodeInvalidArgument, cerr.Code())
	require.Contains(t, cerr.Message(), "not a Mastercard Gateway host")
}

func TestOnlyTheCheckoutAPIRefusesOtherWebsites(t *testing.T) {
	a := newAPI(t, 30)
	preflight := func(procedure string) string {
		req, err := http.NewRequestWithContext(a.ctx, http.MethodOptions, a.url+procedure, nil)
		require.NoError(t, err)
		req.Header.Set("Origin", "https://elsewhere.example")
		req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		req.Header.Set("Access-Control-Request-Headers", "authorization,content-type")
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		return res.Header.Get("Access-Control-Allow-Origin")
	}

	require.Empty(t, preflight(checkoutv1connect.CheckoutServiceCreateAttemptProcedure))
	require.Equal(t, "*", preflight("/v1/checkoutSessions"))
}

func TestUpdateMasksAndPagesThroughTheAPI(t *testing.T) {
	a := newAPI(t, 30)
	created, err := a.links.CreatePaymentLink(a.asMerchant(), &paymentspbv1.CreatePaymentLinkRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, Amount: "5.000", CurrencyCode: "BHD", Description: "Gym month",
		ExpireTime: timestamppb.New(time.Now().Add(48 * time.Hour)),
	})
	require.NoError(t, err)

	cleared, err := a.links.UpdatePaymentLink(a.asMerchant(), &paymentspbv1.UpdatePaymentLinkRequest{
		PaymentLinkId: created.Id, PaymentLink: &paymentspbv1.PaymentLink{}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"expire_time"}},
	})
	require.NoError(t, err)
	require.Nil(t, cleared.ExpireTime, "naming expire_time and leaving it unset clears it")
	require.True(t, cleared.GetActive(), "fields outside the mask stay")

	whole, err := a.links.UpdatePaymentLink(a.asMerchant(), &paymentspbv1.UpdatePaymentLinkRequest{
		PaymentLinkId: created.Id, PaymentLink: &paymentspbv1.PaymentLink{}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"*"}},
	})
	require.NoError(t, err)
	require.False(t, whole.GetActive(), "* replaces every field that can change")

	_, err = a.links.UpdatePaymentLink(a.asArabicMerchant(), &paymentspbv1.UpdatePaymentLinkRequest{
		PaymentLinkId: created.Id, PaymentLink: &paymentspbv1.PaymentLink{}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"amount"}},
	})
	got := explain(t, err)
	require.Equal(t, connect.CodeInvalidArgument, got.code)
	require.Equal(t, "UPDATE_MASK_INVALID", got.reason)
	require.Equal(t, "amount", got.metadata["path"])
	require.Equal(t, "يذكر update_mask الحقل amount، ولا يمكن تغييره.", got.localized)

	cs := a.session()
	a.fake.WillForToken("tok-declined", gatewaytest.Decline)
	_, err = a.checkout.CreateAttempt(a.asCustomer(cs.ClientSecret), attemptRequest(cs.PaymentIntent.Id, "tok-declined"))
	require.NoError(t, err)
	a.fake.WillForToken("tok-declined-again", gatewaytest.Decline)
	_, err = a.checkout.CreateAttempt(a.asCustomer(cs.ClientSecret), attemptRequest(cs.PaymentIntent.Id, "tok-declined-again"))
	require.NoError(t, err)

	first, err := a.intents.ListAttempts(a.asMerchant(), &paymentspbv1.ListAttemptsRequest{PaymentIntentId: cs.PaymentIntent.Id, PageSize: 1})
	require.NoError(t, err)
	require.Len(t, first.Attempts, 1)
	require.NotEmpty(t, first.NextPageToken)
	second, err := a.intents.ListAttempts(a.asMerchant(), &paymentspbv1.ListAttemptsRequest{PaymentIntentId: cs.PaymentIntent.Id, PageSize: 1, PageToken: first.NextPageToken})
	require.NoError(t, err)
	require.Len(t, second.Attempts, 1)
	require.Empty(t, second.NextPageToken)
	require.NotEqual(t, first.Attempts[0].Id, second.Attempts[0].Id)
	require.True(t, first.Attempts[0].CreateTime.AsTime().After(second.Attempts[0].CreateTime.AsTime()), "newest first")
}

func TestTheSignInEmailIsInTheCallersLanguage(t *testing.T) {
	a := newAPI(t, 30)

	_, err := a.auth.StartEmailSignIn(with(a.ctx, map[string]string{"Accept-Language": "ar"}), &authpbv1.StartEmailSignInRequest{Email: "abualbaqa.alrundi@example.com"})
	require.NoError(t, err)
	arabic := a.mail.last(t)
	require.True(t, strings.HasPrefix(arabic.Subject, "رمز الدخول إلى فِضْرَق: "))
	require.Contains(t, arabic.HTML, `dir="rtl"`)
	require.Contains(t, arabic.Text, "10 دقائق")

	_, err = a.auth.StartEmailSignIn(a.ctx, &authpbv1.StartEmailSignInRequest{Email: "omar@example.com"})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(a.mail.last(t).Subject, "Your Fidraq code is "))
}

func TestGatewaysPageWithinTheirAccount(t *testing.T) {
	a := newAPI(t, 30)
	other, _ := a.seed.AccountWithOwner()
	a.seed.Gateway(other.ID, store.EnvironmentTest)
	second := a.seed.UnverifiedGateway(a.account.ID, store.EnvironmentTest)
	mine := map[string]bool{
		publicid.Encode(publicid.Gateway, a.gateway.ID): true,
		publicid.Encode(publicid.Gateway, second.ID):    true,
	}

	seen := map[string]bool{}
	token := ""
	for {
		res, err := a.gateways.ListGateways(a.asMerchant(), &gatewaypbv1.ListGatewaysRequest{
			AccountId: a.accountID(), Environment: gatewaypbv1.Environment_TEST, PageSize: 1, PageToken: token,
		})
		require.NoError(t, err)
		require.LessOrEqual(t, len(res.Gateways), 1)
		for _, g := range res.Gateways {
			seen[g.Id] = true
		}
		if res.NextPageToken == "" {
			break
		}
		token = res.NextPageToken
	}
	require.Equal(t, mine, seen, "every page holds only this account's gateways")

	theirs, err := a.gateways.ListGateways(a.asMerchant(), &gatewaypbv1.ListGatewaysRequest{
		AccountId: publicid.Encode(publicid.Account, other.ID), Environment: gatewaypbv1.Environment_TEST,
	})
	require.NoError(t, err)
	require.Empty(t, theirs.Gateways, "another account's gateways are not listed")
}

func TestASessionsTTLIsCheckedThroughTheAPI(t *testing.T) {
	a := newAPI(t, 30)
	create := func(ttl *durationpb.Duration) (*paymentspbv1.CheckoutSession, error) {
		return a.sessions.CreateCheckoutSession(a.asMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{
			AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, Amount: "1.000", CurrencyCode: "BHD", Ttl: ttl,
		})
	}

	cs, err := create(nil)
	require.NoError(t, err)
	require.WithinDuration(t, cs.CreateTime.AsTime().Add(24*time.Hour), cs.ExpireTime.AsTime(), time.Second, "unset means 24 hours")

	for name, c := range map[string]struct {
		ttl    *durationpb.Duration
		reason string
	}{
		"too short": {durationpb.New(14 * time.Minute), "SESSION_LIFETIME_OUT_OF_RANGE"},
		"too long":  {durationpb.New(31 * 24 * time.Hour), "SESSION_LIFETIME_OUT_OF_RANGE"},
		"zero":      {durationpb.New(0), "DURATION_NOT_POSITIVE"},
		"negative":  {durationpb.New(-time.Hour), "DURATION_NOT_POSITIVE"},
	} {
		_, err := create(c.ttl)
		got := explain(t, err)
		require.Equal(t, connect.CodeInvalidArgument, got.code, name)
		require.Equal(t, c.reason, got.reason, name)
	}
}

func TestListsShowAnOverdueSessionAsExpired(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.session()
	id, err := publicid.Decode(publicid.Session, cs.Id)
	require.NoError(t, err)
	_, err = a.db.Exec(a.ctx, "UPDATE checkout_sessions SET expires_at = now() - interval '1 minute' WHERE id = $1", id)
	require.NoError(t, err)

	sessions, err := a.sessions.ListCheckoutSessions(a.asMerchant(), &paymentspbv1.ListCheckoutSessionsRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST,
	})
	require.NoError(t, err)
	require.Len(t, sessions.CheckoutSessions, 1)
	require.Equal(t, paymentspbv1.CheckoutSession_EXPIRED, sessions.CheckoutSessions[0].State)
	require.Equal(t, paymentspbv1.PaymentIntent_CANCELED, sessions.CheckoutSessions[0].PaymentIntent.State)

	open, err := a.intents.ListPaymentIntents(a.asMerchant(), &paymentspbv1.ListPaymentIntentsRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, States: []paymentspbv1.PaymentIntent_State{paymentspbv1.PaymentIntent_REQUIRES_PAYMENT_METHOD, paymentspbv1.PaymentIntent_REQUIRES_ACTION},
	})
	require.NoError(t, err)
	require.Empty(t, open.PaymentIntents, "an intent whose session ran out is not listed as still payable")
}

func TestCreateAndGetAgreeOnThePayer(t *testing.T) {
	a := newAPI(t, 30)
	created, err := a.sessions.CreateCheckoutSession(a.asMerchant(), &paymentspbv1.CreateCheckoutSessionRequest{
		AccountId: a.accountID(), Environment: paymentspbv1.Environment_TEST, Amount: "1.000", CurrencyCode: "BHD",
		CustomerDetails: &paymentspbv1.CustomerDetails{Name: "Saleh", Email: "abualbaqa.alrundi@example.com"},
	})
	require.NoError(t, err)
	got, err := a.sessions.GetCheckoutSession(a.asMerchant(), &paymentspbv1.GetCheckoutSessionRequest{CheckoutSessionId: created.Id})
	require.NoError(t, err)
	require.Equal(t, "Saleh", created.PaymentIntent.CustomerDetails.GetName())
	require.True(t, proto.Equal(got.PaymentIntent.CustomerDetails, created.PaymentIntent.CustomerDetails))
}

func TestAnIdempotencyKeyMustBeAVersion4UUID(t *testing.T) {
	a := newAPI(t, 30)
	cs := a.session()
	r := attemptRequest(cs.PaymentIntent.Id, "tok")
	r.IdempotencyKey = "6f1c3a52-6a0e-1c35-9a59-2d1f0b7e8c41"
	_, err := a.checkout.CreateAttempt(a.asCustomer(cs.ClientSecret), r)
	require.Equal(t, "IDEMPOTENCY_KEY_INVALID", explain(t, err).reason, "a version 1 UUID")

	r.IdempotencyKey = "urn:uuid:" + uuid.NewString()
	_, err = a.checkout.CreateAttempt(a.asCustomer(cs.ClientSecret), r)
	got := explain(t, err)
	require.Equal(t, connect.CodeInvalidArgument, got.code)
	require.Equal(t, "idempotency_key", got.violations[0].GetField())
}

func (a *api) accountID() string {
	return publicid.Encode(publicid.Account, a.account.ID)
}

func TestTheWorkspaceNamesTheUserAndUsesPrefixedIDs(t *testing.T) {
	a := build(t, 100)

	ws, err := a.work.GetWorkspace(a.asMerchant(), &workspacepbv1.GetWorkspaceRequest{})

	require.NoError(t, err)
	require.Equal(t, a.user.Email, ws.GetUser().GetEmail())
	require.Equal(t, a.user.Name, ws.GetUser().GetDisplayName())
	require.Len(t, ws.Organizations, 1)
	require.True(t, strings.HasPrefix(ws.Organizations[0].Id, "org_"))
	require.Equal(t, a.accountID(), ws.Organizations[0].Accounts[0].Id)
}

func TestTheCardElementIsToldToRunTheDeviceCheckThenGoOn(t *testing.T) {
	a := newAPI(t, 30)
	a.fake.CheckDevices()
	cs := a.session()
	a.fake.WillForToken("tok-device", gatewaytest.ChallengeThenApprove)

	created, err := a.checkout.CreateAttempt(a.asCustomer(cs.ClientSecret), attemptRequest(cs.PaymentIntent.Id, "tok-device"))
	require.NoError(t, err)

	require.Equal(t, checkoutpbv1.Attempt_REQUIRES_ACTION, created.State)
	check := created.NextAction.GetDeviceCheck()
	require.NotNil(t, check)
	require.Equal(t, "https://acs.fake.gateway.test/method", check.Url)
	require.Equal(t, "fake-method-data", check.Fields["threeDSMethodData"])
	require.Equal(t, 10*time.Second, check.WaitLimit.AsDuration())

	next, err := a.checkout.ContinueAttempt(a.asCustomer(cs.ClientSecret), &checkoutpbv1.ContinueAttemptRequest{AttemptId: created.Id})
	require.NoError(t, err)
	require.Equal(t, checkoutpbv1.Attempt_REQUIRES_ACTION, next.State)
	require.NotNil(t, next.NextAction.GetFormPost(), "the customer's own call goes on at once, to the bank's page")
}
