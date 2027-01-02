package payments

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	identitystore "github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
	"github.com/fidraq/fidraq/khazina/internal/testutil/seed"
)

type shop struct {
	t        *testing.T
	ctx      context.Context
	db       testutil.TestDB
	q        *store.Queries
	seed     *seed.Seed
	fake     *gatewaytest.Fake
	intents  *Intents
	sessions *Sessions
	links    *Links
	domains  *Domains
	account  identitystore.Account
	user     identitystore.User
	gateway  store.Gateway
	keys     int
}

func newShop(t *testing.T) *shop {
	db := testutil.SetupIsolatedDB(t)
	q := store.New(db.Pool)
	s := seed.New(t, db.Pool)
	account, user := s.AccountWithOwner()
	fake := gatewaytest.New()
	c := &core{db: db.Pool, queries: q, accounts: identity.NewAccounts(db.Pool), jobs: testutil.Jobs(t, db.Pool), gateways: resolver{adapter: fake}, checkoutURL: "https://checkout.fidraq.test", secrets: testSecrets, events: testEvents{}}
	sh := &shop{
		t: t, ctx: context.Background(), db: db, q: q, seed: s, fake: fake,
		intents: &Intents{c: c}, sessions: &Sessions{c: c}, links: &Links{c: c}, domains: &Domains{c: c},
		account: account, user: user,
	}
	sh.gateway = sh.activeGateway(`{"card_brands":["mastercard"],"currencies":["BHD"]}`)
	return sh
}

func (s *shop) activeGateway(capabilities string) store.Gateway {
	s.t.Helper()
	g := s.seed.UnverifiedGateway(s.account.ID, store.EnvironmentTest)
	now, err := s.q.Now(s.ctx)
	require.NoError(s.t, err)
	_, err = s.q.SetGatewayCapabilities(s.ctx, store.SetGatewayCapabilitiesParams{ID: g.ID, CheckedSecret: g.Secret, Capabilities: []byte(capabilities), Now: now})
	require.NoError(s.t, err)
	var caps gateway.Capabilities
	require.NoError(s.t, json.Unmarshal([]byte(capabilities), &caps))
	_, err = s.q.RouteCurrencies(s.ctx, store.RouteCurrenciesParams{AccountID: g.AccountID, Environment: g.Environment, Currencies: caps.Currencies, GatewayID: g.ID, Now: now})
	require.NoError(s.t, err)
	return g
}

func (s *shop) asUser() context.Context {
	return WithCaller(s.ctx, User{UserID: s.user.ID})
}

func (s *shop) asCustomer(session *CheckoutSession) context.Context {
	return WithCaller(s.ctx, Customer{SessionID: session.ID, Key: PublishableKey{AccountID: session.AccountID, Environment: session.Environment}})
}

func (s *shop) session(change ...func(*CreateCheckoutSessionRequest)) *CheckoutSession {
	s.t.Helper()
	r := CreateCheckoutSessionRequest{
		AccountID:   s.account.ID,
		Environment: store.EnvironmentTest,
		Money:       Money{Amount: "1.250", Currency: "BHD"},
		Description: "Order 1001",
	}
	for _, c := range change {
		c(&r)
	}
	cs, err := s.sessions.Create(s.asUser(), r)
	require.NoError(s.t, err)
	return cs
}

func (s *shop) attemptRequest(cs *CheckoutSession, token string) CreateAttemptRequest {
	s.keys++
	return CreateAttemptRequest{
		IntentID:       cs.Intent.ID,
		IdempotencyKey: uuid.NewString(),
		Method:         gateway.MethodCard,
		CardToken:      token,
		Browser:        gateway.Browser{AcceptHeader: "text/html", Language: "en", ScreenWidth: 390, ScreenHeight: 844, ColorDepth: 24, TimeZoneOffset: -180},
		PayerIP:        netip.MustParseAddr("212.26.0.1"),
		PayerUserAgent: "Mozilla/5.0",
		Customer:       payer(cs.Customer, CustomerDetails{Name: "Saleh Al-Rundi", Email: "abualbaqa.alrundi@example.com"}).without(cs.Customer),
	}
}

func (s *shop) pay(cs *CheckoutSession, token string, o gatewaytest.Outcome) *CheckoutAttempt {
	s.t.Helper()
	s.fake.WillForToken(token, o)
	a, err := s.intents.CreateAttempt(s.asCustomer(cs), s.attemptRequest(cs, token))
	require.NoError(s.t, err)
	return a
}

func (s *shop) view(cs *CheckoutSession) *CheckoutView {
	s.t.Helper()
	v, err := s.sessions.View(s.asCustomer(cs), ViewCheckoutSessionRequest{ID: cs.ID})
	require.NoError(s.t, err)
	return v
}

func TestAPaymentWithAChallenge(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	require.Equal(t, store.CheckoutSessionStatusOpen, cs.Status)
	require.Equal(t, money.MinorAmount(1250), cs.Intent.Amount)
	require.Equal(t, money.Currency("BHD"), cs.Intent.Currency)

	v := s.view(cs)
	require.Equal(t, "Test Account", v.MerchantName)
	require.Equal(t, []gateway.MethodType{gateway.MethodCard}, v.Methods)
	require.Nil(t, v.ActiveAttempt)

	cfg, err := s.sessions.PrepareMethod(s.asCustomer(cs), PrepareMethodRequest{SessionID: cs.ID, Method: gateway.MethodCard})
	require.NoError(t, err)
	require.Equal(t, "https://fake.gateway.test/hosted-fields.js", cfg.Card.(gateway.MPGSHostedSession).ScriptURL)

	a := s.pay(cs, "tok-challenge", gatewaytest.ChallengeThenApprove)
	require.Equal(t, requiresAction, a.Status)
	require.NotNil(t, a.NextAction.FormPost)
	require.Equal(t, "4242", a.PaymentMethodDetails.Card.Last4)
	require.Equal(t, a.ID, s.view(cs).ActiveAttempt.ID)

	polled, err := s.intents.GetAttempt(s.asCustomer(cs), GetAttemptRequest{ID: a.ID})
	require.NoError(t, err)
	require.Equal(t, requiresAction, polled.Status)
	require.Zero(t, s.fake.Continues(a.ID))

	paid, err := s.intents.ContinueAttempt(s.asCustomer(cs), ContinueAttemptRequest{ID: a.ID})
	require.NoError(t, err)
	require.Equal(t, succeeded, paid.Status)
	require.Equal(t, 1, s.fake.Charges(a.ID))

	after := s.view(cs)
	require.Equal(t, store.CheckoutSessionStatusComplete, after.Status)
	require.Equal(t, store.PaymentIntentStatusSucceeded, after.IntentStatus)
	require.Empty(t, after.Methods)
	require.Nil(t, after.ActiveAttempt)
}

func TestAFrictionlessPaymentIsPaidInOneCall(t *testing.T) {
	s := newShop(t)
	cs := s.session()

	a := s.pay(cs, "tok-ok", gatewaytest.Approve)

	require.Equal(t, succeeded, a.Status)
	attempts, err := s.intents.ListAttempts(s.asUser(), ListAttemptsRequest{IntentID: cs.Intent.ID})
	require.NoError(t, err)
	require.Equal(t, store.AuthenticationStatusAuthenticated, attempts.Items[0].Authentication.Status)
}

func TestADeclinedCardCanBeRetried(t *testing.T) {
	s := newShop(t)
	cs := s.session()

	declined := s.pay(cs, "tok-declined", gatewaytest.Decline)
	require.Equal(t, failed, declined.Status)
	require.Equal(t, "card_declined", declined.FailureCode)
	require.Equal(t, store.PaymentIntentStatusRequiresPaymentMethod, s.view(cs).IntentStatus)

	paid := s.pay(cs, "tok-ok", gatewaytest.Approve)
	require.Equal(t, succeeded, paid.Status)
	attempts, err := s.intents.ListAttempts(s.asUser(), ListAttemptsRequest{IntentID: cs.Intent.ID})
	require.NoError(t, err)
	require.Len(t, attempts.Items, 2)
}

func TestADoubleClickReturnsTheSameAttempt(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	s.fake.WillForToken("tok", gatewaytest.ChallengeThenApprove)
	r := s.attemptRequest(cs, "tok")

	first, err := s.intents.CreateAttempt(s.asCustomer(cs), r)
	require.NoError(t, err)
	second, err := s.intents.CreateAttempt(s.asCustomer(cs), r)
	require.NoError(t, err)

	require.Equal(t, first.ID, second.ID)
	shouted := r
	shouted.IdempotencyKey = strings.ToUpper(r.IdempotencyKey)
	third, err := s.intents.CreateAttempt(s.asCustomer(cs), shouted)
	require.NoError(t, err)
	require.Equal(t, first.ID, third.ID, "a UUID is the same in any case")
	require.Equal(t, 1, s.fake.Starts(first.ID))

	other := s.session()
	reused := s.attemptRequest(other, "tok")
	reused.IdempotencyKey = r.IdempotencyKey
	_, err = s.intents.CreateAttempt(s.asCustomer(other), reused)
	require.ErrorIs(t, err, ErrIdempotencyMismatch)
}

func TestASecondTabMustTakeOver(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	first := s.pay(cs, "tok-challenge", gatewaytest.ChallengeThenApprove)

	_, err := s.intents.CreateAttempt(s.asCustomer(cs), s.attemptRequest(cs, "tok-ok"))
	var active *ActiveAttemptError
	require.ErrorAs(t, err, &active)
	require.Equal(t, first.ID, active.Attempt.ID)

	s.fake.WillForToken("tok-ok", gatewaytest.Approve)
	r := s.attemptRequest(cs, "tok-ok")
	r.TakeOver = &first.ID
	second, err := s.intents.CreateAttempt(s.asCustomer(cs), r)
	require.NoError(t, err)
	require.Equal(t, succeeded, second.Status)

	taken, err := s.intents.GetAttempt(s.asCustomer(cs), GetAttemptRequest{ID: first.ID})
	require.NoError(t, err)
	require.Equal(t, store.PaymentAttemptStatusCanceled, taken.Status)
	require.Equal(t, store.PaymentAttemptCancellationReasonCustomerCanceled, taken.CancellationReason)
}

func TestTheCustomersCancelButton(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	a := s.pay(cs, "tok-challenge", gatewaytest.ChallengeThenApprove)

	canceled, err := s.intents.CancelAttempt(s.asCustomer(cs), CancelAttemptRequest{ID: a.ID})

	require.NoError(t, err)
	require.Equal(t, store.PaymentAttemptStatusCanceled, canceled.Status)
	require.Nil(t, s.view(cs).ActiveAttempt)
	require.Equal(t, store.CheckoutSessionStatusOpen, s.view(cs).Status)
}

func TestARefusedTokenCreatesNothing(t *testing.T) {
	s := newShop(t)
	cs := s.session()

	_, err := s.intents.CreateAttempt(s.asCustomer(cs), s.attemptRequest(cs, gatewaytest.InvalidToken))

	require.ErrorIs(t, err, ErrInvalid)
	attempts, err := s.intents.ListAttempts(s.asUser(), ListAttemptsRequest{IntentID: cs.Intent.ID})
	require.NoError(t, err)
	require.Empty(t, attempts.Items)
}

func TestTheCheckoutStopsAtTenAttempts(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	for range maxAttemptsPerIntent {
		require.Equal(t, failed, s.pay(cs, "tok-declined", gatewaytest.Decline).Status)
	}

	_, err := s.intents.CreateAttempt(s.asCustomer(cs), s.attemptRequest(cs, gatewaytest.InvalidToken))

	require.ErrorIs(t, err, ErrRateLimited, "the card was checked although the attempt could not be inserted")
}

func TestBadAttemptRequestsAreRefused(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	for name, change := range map[string]func(*CreateAttemptRequest){
		"no key":          func(r *CreateAttemptRequest) { r.IdempotencyKey = "" },
		"key not a uuid":  func(r *CreateAttemptRequest) { r.IdempotencyKey = "order-1001" },
		"key not v4":      func(r *CreateAttemptRequest) { r.IdempotencyKey = "6f1c3a52-6a0e-1c35-9a59-2d1f0b7e8c41" },
		"key in braces":   func(r *CreateAttemptRequest) { r.IdempotencyKey = "{" + uuid.NewString() + "}" },
		"not a card":      func(r *CreateAttemptRequest) { r.Method = gateway.MethodType("bank_transfer") },
		"no token":        func(r *CreateAttemptRequest) { r.CardToken = "" },
		"no ip":           func(r *CreateAttemptRequest) { r.PayerIP = netip.Addr{} },
		"bad phone":       func(r *CreateAttemptRequest) { r.Customer.Phone = "call me" },
		"bad email":       func(r *CreateAttemptRequest) { r.Customer.Email = "not-an-email" },
		"long user agent": func(r *CreateAttemptRequest) { r.PayerUserAgent = strings.Repeat("a", 1001) },
		"long token":      func(r *CreateAttemptRequest) { r.CardToken = strings.Repeat("t", 257) },
		"negative width":  func(r *CreateAttemptRequest) { r.Browser.ScreenWidth = -1 },
		"huge screen":     func(r *CreateAttemptRequest) { r.Browser.ScreenHeight = maxScreenSide + 1 },
		"color depth":     func(r *CreateAttemptRequest) { r.Browser.ColorDepth = 65 },
		"time zone":       func(r *CreateAttemptRequest) { r.Browser.TimeZoneOffset = 841 },
		"long language":   func(r *CreateAttemptRequest) { r.Browser.Language = strings.Repeat("e", 36) },
		"long accept":     func(r *CreateAttemptRequest) { r.Browser.AcceptHeader = strings.Repeat("a", 2049) },
		"nul user agent":  func(r *CreateAttemptRequest) { r.PayerUserAgent = "Mozilla\x00" },
		"bad utf-8 name":  func(r *CreateAttemptRequest) { r.Customer.Name = "Saleh\xff" },
	} {
		r := s.attemptRequest(cs, "tok")
		change(&r)
		_, err := s.intents.CreateAttempt(s.asCustomer(cs), r)
		require.ErrorIs(t, err, ErrInvalid, name)
	}
}

func TestCustomerDetailsSetByTheMerchantAreLocked(t *testing.T) {
	s := newShop(t)
	cs := s.session(func(r *CreateCheckoutSessionRequest) { r.Customer = CustomerDetails{Name: "Saleh"} })

	r := s.attemptRequest(cs, "tok-ok")
	r.Customer = CustomerDetails{Name: "Someone else"}
	_, err := s.intents.CreateAttempt(s.asCustomer(cs), r)
	require.ErrorIs(t, err, ErrInvalid)

	s.fake.WillForToken("tok-ok", gatewaytest.Approve)
	r = s.attemptRequest(cs, "tok-ok")
	r.Customer = CustomerDetails{Name: "Saleh", Phone: "+966 50 000 0000", Email: "abualbaqa.alrundi@example.com"}
	a, err := s.intents.CreateAttempt(s.asCustomer(cs), r)
	require.NoError(t, err)
	require.Equal(t, CustomerDetails{Name: "Saleh"}, s.view(cs).Customer)
	require.Equal(t, CustomerDetails{Phone: "+966500000000", Email: "abualbaqa.alrundi@example.com"}, a.Customer)
}

func TestATypoOnADeclinedCardCanBeFixed(t *testing.T) {
	s := newShop(t)
	cs := s.session()

	s.fake.WillForToken("tok-declined", gatewaytest.Decline)
	r := s.attemptRequest(cs, "tok-declined")
	r.Customer = CustomerDetails{Name: "Saleh Al-Rundi", Email: "abualbaqa.alrundi@exampel.com"}
	declined, err := s.intents.CreateAttempt(s.asCustomer(cs), r)
	require.NoError(t, err)
	require.Equal(t, failed, declined.Status)

	s.fake.WillForToken("tok-ok", gatewaytest.Approve)
	r = s.attemptRequest(cs, "tok-ok")
	r.Customer = CustomerDetails{Name: "Saleh Al-Rundi", Email: "abualbaqa.alrundi@example.com"}
	paid, err := s.intents.CreateAttempt(s.asCustomer(cs), r)
	require.NoError(t, err)
	require.Equal(t, "abualbaqa.alrundi@example.com", paid.Customer.Email)
	require.Equal(t, CustomerDetails{}, s.view(cs).Customer)
}

func TestIdsReachOnlyWhatTheyOwn(t *testing.T) {
	s := newShop(t)
	mine := s.session()
	theirs := s.session()
	theirAttempt := s.pay(theirs, "tok-challenge", gatewaytest.ChallengeThenApprove)
	me := s.asCustomer(mine)

	for name, call := range map[string]func() error{
		"view": func() error { _, err := s.sessions.View(me, ViewCheckoutSessionRequest{ID: theirs.ID}); return err },
		"prepare": func() error {
			_, err := s.sessions.PrepareMethod(me, PrepareMethodRequest{SessionID: theirs.ID, Method: gateway.MethodCard})
			return err
		},
		"attempt": func() error { _, err := s.intents.CreateAttempt(me, s.attemptRequest(theirs, "tok")); return err },
		"poll":    func() error { _, err := s.intents.GetAttempt(me, GetAttemptRequest{ID: theirAttempt.ID}); return err },
		"continue": func() error {
			_, err := s.intents.ContinueAttempt(me, ContinueAttemptRequest{ID: theirAttempt.ID})
			return err
		},
		"cancel": func() error {
			_, err := s.intents.CancelAttempt(me, CancelAttemptRequest{ID: theirAttempt.ID})
			return err
		},
		"intent":      func() error { _, err := s.intents.Get(me, GetPaymentIntentRequest{ID: mine.Intent.ID}); return err },
		"cancel mine": func() error { _, err := s.sessions.Cancel(me, CancelCheckoutSessionRequest{ID: mine.ID}); return err },
		"merchant attempt calls": func() error {
			_, err := s.intents.GetAttempt(s.asUser(), GetAttemptRequest{ID: theirAttempt.ID})
			return err
		},
	} {
		require.ErrorIs(t, call(), ErrNotFound, name)
	}

	_, stranger := s.seed.AccountWithOwner()
	them := WithCaller(s.ctx, User{UserID: stranger.ID})
	for name, call := range map[string]func() error{
		"get intent":     func() error { _, err := s.intents.Get(them, GetPaymentIntentRequest{ID: mine.Intent.ID}); return err },
		"cancel session": func() error { _, err := s.sessions.Cancel(them, CancelCheckoutSessionRequest{ID: mine.ID}); return err },
		"view session":   func() error { _, err := s.sessions.Get(them, GetCheckoutSessionRequest{ID: mine.ID}); return err },
		"attempts": func() error {
			_, err := s.intents.ListAttempts(them, ListAttemptsRequest{IntentID: theirs.Intent.ID})
			return err
		},
		"requests": func() error {
			_, err := s.intents.ListGatewayRequests(them, ListGatewayRequestsRequest{IntentID: theirs.Intent.ID})
			return err
		},
		"create session": func() error {
			_, err := s.sessions.Create(them, CreateCheckoutSessionRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "1.000", Currency: "BHD"}})
			return err
		},
	} {
		require.ErrorIs(t, call(), ErrNotFound, name)
	}
	list, err := s.intents.List(them, ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest})
	require.NoError(t, err)
	require.Empty(t, list.Items)

	_, err = s.sessions.Get(s.ctx, GetCheckoutSessionRequest{ID: mine.ID})
	require.ErrorIs(t, err, ErrUnauthenticated)
}

func TestEachCallerReachesOnlyItsOwnDoors(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	a := s.pay(cs, "tok-challenge", gatewaytest.ChallengeThenApprove)
	link, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym"})
	require.NoError(t, err)
	customer, visitor, user := s.asCustomer(cs), WithCaller(s.ctx, Visitor{}), s.asUser()
	test := store.EnvironmentTest
	open := OpenPaymentLinkRequest{ID: link.ID}

	for name, call := range map[string]func() error{
		"customer creates a session": func() error {
			_, err := s.sessions.Create(customer, CreateCheckoutSessionRequest{AccountID: s.account.ID, Environment: test, Money: Money{Amount: "1.000", Currency: "BHD"}})
			return err
		},
		"customer lists sessions": func() error {
			_, err := s.sessions.List(customer, ListCheckoutSessionsRequest{AccountID: s.account.ID, Environment: test})
			return err
		},
		"customer cancels the session": func() error {
			_, err := s.sessions.Cancel(customer, CancelCheckoutSessionRequest{ID: cs.ID})
			return err
		},
		"customer gets the intent": func() error { _, err := s.intents.Get(customer, GetPaymentIntentRequest{ID: cs.Intent.ID}); return err },
		"customer cancels the intent": func() error {
			_, err := s.intents.Cancel(customer, CancelPaymentIntentRequest{ID: cs.Intent.ID})
			return err
		},
		"customer lists intents": func() error {
			_, err := s.intents.List(customer, ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: test})
			return err
		},
		"customer lists attempts": func() error {
			_, err := s.intents.ListAttempts(customer, ListAttemptsRequest{IntentID: cs.Intent.ID})
			return err
		},
		"customer reads the request log": func() error {
			_, err := s.intents.ListGatewayRequests(customer, ListGatewayRequestsRequest{IntentID: cs.Intent.ID})
			return err
		},
		"customer creates a link": func() error {
			_, err := s.links.Create(customer, CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: test, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "x"})
			return err
		},
		"customer lists links": func() error {
			_, err := s.links.List(customer, ListPaymentLinksRequest{AccountID: s.account.ID, Environment: test})
			return err
		},
		"customer reads a link": func() error { _, err := s.links.Get(customer, GetPaymentLinkRequest{ID: link.ID}); return err },
		"customer updates a link": func() error {
			_, err := s.links.Update(customer, UpdatePaymentLinkRequest{ID: link.ID, IsActive: ptr.To(false)})
			return err
		},
		"customer opens a link":   func() error { _, err := s.links.Open(customer, open); return err },
		"visitor views a session": func() error { _, err := s.sessions.View(visitor, ViewCheckoutSessionRequest{ID: cs.ID}); return err },
		"customer reads the merchant's session": func() error {
			_, err := s.sessions.Get(customer, GetCheckoutSessionRequest{ID: cs.ID})
			return err
		},
		"visitor prepares a card": func() error {
			_, err := s.sessions.PrepareMethod(visitor, PrepareMethodRequest{SessionID: cs.ID, Method: gateway.MethodCard})
			return err
		},
		"visitor pays":    func() error { _, err := s.intents.CreateAttempt(visitor, s.attemptRequest(cs, "tok")); return err },
		"visitor polls":   func() error { _, err := s.intents.GetAttempt(visitor, GetAttemptRequest{ID: a.ID}); return err },
		"visitor cancels": func() error { _, err := s.intents.CancelAttempt(visitor, CancelAttemptRequest{ID: a.ID}); return err },
		"merchant pays":   func() error { _, err := s.intents.CreateAttempt(user, s.attemptRequest(cs, "tok")); return err },
		"merchant prepares a card": func() error {
			_, err := s.sessions.PrepareMethod(user, PrepareMethodRequest{SessionID: cs.ID, Method: gateway.MethodCard})
			return err
		},
		"merchant continues": func() error { _, err := s.intents.ContinueAttempt(user, ContinueAttemptRequest{ID: a.ID}); return err },
		"merchant presses the customer's cancel": func() error {
			_, err := s.intents.CancelAttempt(user, CancelAttemptRequest{ID: a.ID})
			return err
		},
		"merchant opens a link": func() error { _, err := s.links.Open(user, open); return err },
	} {
		require.ErrorIs(t, call(), ErrNotFound, name)
	}

	_, stranger := s.seed.AccountWithOwner()
	them := WithCaller(s.ctx, User{UserID: stranger.ID})
	_, err = s.links.Get(them, GetPaymentLinkRequest{ID: link.ID})
	require.ErrorIs(t, err, ErrNotFound)
	_, err = s.links.Update(them, UpdatePaymentLinkRequest{ID: link.ID, IsActive: ptr.To(false)})
	require.ErrorIs(t, err, ErrNotFound)
	_, err = s.links.Create(them, CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: test, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "x"})
	require.ErrorIs(t, err, ErrNotFound)
	theirLinks, err := s.links.List(them, ListPaymentLinksRequest{AccountID: s.account.ID, Environment: test})
	require.NoError(t, err)
	require.Empty(t, theirLinks.Items)
}

func TestCheckoutNeedsAGatewayForTheCurrency(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	_, err := s.q.UnrouteGateway(s.ctx, s.gateway.ID)
	require.NoError(t, err)

	_, err = s.sessions.Create(s.asUser(), CreateCheckoutSessionRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "1.000", Currency: "BHD"}})
	require.ErrorIs(t, err, ErrConflict)
	require.Empty(t, s.view(cs).Methods)
	_, err = s.sessions.PrepareMethod(s.asCustomer(cs), PrepareMethodRequest{SessionID: cs.ID, Method: gateway.MethodCard})
	require.ErrorIs(t, err, ErrConflict)

	s.activeGateway(`{"card_brands":["mastercard"],"currencies":["SAR"]}`)
	_, err = s.sessions.Create(s.asUser(), CreateCheckoutSessionRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "1.000", Currency: "BHD"}})
	require.ErrorIs(t, err, ErrInvalid)
}

func TestBadSessionRequestsAreRefused(t *testing.T) {
	s := newShop(t)
	for name, change := range map[string]func(*CreateCheckoutSessionRequest){
		"zero amount":      func(r *CreateCheckoutSessionRequest) { r.Money.Amount = "0" },
		"negative amount":  func(r *CreateCheckoutSessionRequest) { r.Money.Amount = "-1" },
		"too many digits":  func(r *CreateCheckoutSessionRequest) { r.Money.Amount = "1.2345" },
		"not a number":     func(r *CreateCheckoutSessionRequest) { r.Money.Amount = "ten" },
		"unknown currency": func(r *CreateCheckoutSessionRequest) { r.Money.Currency = "XYZ" },
		"long description": func(r *CreateCheckoutSessionRequest) { r.Description = strings.Repeat("d", maxDescription+1) },
		"long external id": func(r *CreateCheckoutSessionRequest) { r.ExternalID = strings.Repeat("e", maxExternalID+1) },
		"too short":        func(r *CreateCheckoutSessionRequest) { r.ExpiresIn = time.Minute },
		"too long":         func(r *CreateCheckoutSessionRequest) { r.ExpiresIn = 31 * 24 * time.Hour },
		"unknown env":      func(r *CreateCheckoutSessionRequest) { r.Environment = "staging" },
		"bad customer":     func(r *CreateCheckoutSessionRequest) { r.Customer.Email = "x" },
		"exponent":         func(r *CreateCheckoutSessionRequest) { r.Money.Amount = "1e3" },
		"huge exponent":    func(r *CreateCheckoutSessionRequest) { r.Money.Amount = "1e999999999" },
		"plus sign":        func(r *CreateCheckoutSessionRequest) { r.Money.Amount = "+5" },
		"nul description":  func(r *CreateCheckoutSessionRequest) { r.Description = "Order\x001" },
		"bad utf-8":        func(r *CreateCheckoutSessionRequest) { r.ExternalID = "order-\xff" },
		"bidi override":    func(r *CreateCheckoutSessionRequest) { r.Description = "Order \u202e1001" },
		"line separator":   func(r *CreateCheckoutSessionRequest) { r.Customer.Name = "Saleh\u2028Ali" },
	} {
		r := CreateCheckoutSessionRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "1.250", Currency: "BHD"}}
		change(&r)
		_, err := s.sessions.Create(s.asUser(), r)
		require.ErrorIs(t, err, ErrInvalid, name)
	}
	test := store.EnvironmentTest
	for name, call := range map[string]func() error{
		"page too big": func() error {
			_, err := s.intents.List(s.asUser(), ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: test, Page: Page{Size: maxPageSize + 1}})
			return err
		},
		"unknown status": func() error {
			_, err := s.intents.List(s.asUser(), ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: test, Statuses: []store.PaymentIntentStatus{"paid"}})
			return err
		},
		"intents in an unknown env": func() error {
			_, err := s.intents.List(s.asUser(), ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: "staging"})
			return err
		},
		"sessions in an unknown env": func() error {
			_, err := s.sessions.List(s.asUser(), ListCheckoutSessionsRequest{AccountID: s.account.ID, Environment: "staging"})
			return err
		},
		"gateways in an unknown env": func() error {
			_, err := (&Gateways{c: s.intents.c}).List(s.asUser(), ListGatewaysRequest{AccountID: s.account.ID, Environment: "staging"})
			return err
		},
		"links in an unknown env": func() error {
			_, err := s.links.List(s.asUser(), ListPaymentLinksRequest{AccountID: s.account.ID, Environment: "staging"})
			return err
		},
		"request log page too big": func() error {
			_, err := s.intents.ListGatewayRequests(s.asUser(), ListGatewayRequestsRequest{IntentID: s.session().Intent.ID, Page: Page{Size: -1}})
			return err
		},
	} {
		require.ErrorIs(t, call(), ErrInvalid, name)
	}
}

func TestASessionLastsWhatTheMerchantAsked(t *testing.T) {
	s := newShop(t)
	now, err := s.q.Now(s.ctx)
	require.NoError(t, err)

	standard := s.session()
	long := s.session(func(r *CreateCheckoutSessionRequest) { r.ExpiresIn = 7 * 24 * time.Hour })

	require.WithinDuration(t, now.Add(sessionLifetime), standard.ExpiresAt, time.Minute)
	require.WithinDuration(t, now.Add(7*24*time.Hour), long.ExpiresAt, time.Minute)
}

func TestAnExpiredSessionShowsAsExpired(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	a := s.pay(cs, "tok-challenge", gatewaytest.ChallengeThenApprove)
	_, err := s.db.Pool.Exec(s.ctx, "UPDATE checkout_sessions SET expires_at = NOW() - interval '1 minute' WHERE id = $1", cs.ID)
	require.NoError(t, err)
	_, err = s.db.Pool.Exec(s.ctx, "UPDATE payment_attempts SET expires_at = NOW() - interval '1 minute' WHERE id = $1", a.ID)
	require.NoError(t, err)

	v := s.view(cs)

	require.Equal(t, store.CheckoutSessionStatusExpired, v.Status)
	require.Equal(t, store.PaymentIntentStatusCanceled, v.IntentStatus)
	require.Empty(t, v.Methods)
	_, err = s.intents.CreateAttempt(s.asCustomer(cs), s.attemptRequest(cs, "tok-ok"))
	require.ErrorIs(t, err, ErrConflict)
}

func TestAnExpiredAttemptShowsAsExpiredWhenPolled(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	a := s.pay(cs, "tok-challenge", gatewaytest.ChallengeThenApprove)
	_, err := s.db.Pool.Exec(s.ctx, "UPDATE payment_attempts SET expires_at = NOW() - interval '1 minute' WHERE id = $1", a.ID)
	require.NoError(t, err)

	polled, err := s.intents.GetAttempt(s.asCustomer(cs), GetAttemptRequest{ID: a.ID})

	require.NoError(t, err)
	require.Equal(t, store.PaymentAttemptStatusExpired, polled.Status)
	require.Nil(t, s.view(cs).ActiveAttempt)
}

func TestTheMerchantCancelsASession(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	a := s.pay(cs, "tok-challenge", gatewaytest.ChallengeThenApprove)

	canceled, err := s.sessions.Cancel(s.asUser(), CancelCheckoutSessionRequest{ID: cs.ID})

	require.NoError(t, err)
	require.Equal(t, store.CheckoutSessionStatusCanceled, canceled.Status)
	require.Equal(t, store.PaymentIntentStatusCanceled, canceled.Intent.Status)
	ended, err := s.intents.GetAttempt(s.asCustomer(cs), GetAttemptRequest{ID: a.ID})
	require.NoError(t, err)
	require.Equal(t, store.PaymentAttemptCancellationReasonMerchantCanceled, ended.CancellationReason)
	_, err = s.intents.Cancel(s.asUser(), CancelPaymentIntentRequest{ID: cs.Intent.ID})
	require.ErrorIs(t, err, ErrConflict)
}

func TestAPaidSessionCannotBeCanceled(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	s.pay(cs, "tok-ok", gatewaytest.Approve)

	_, err := s.sessions.Cancel(s.asUser(), CancelCheckoutSessionRequest{ID: cs.ID})

	require.ErrorIs(t, err, ErrConflict)
}

func TestTheMerchantSeesPaymentsAndTheirRequests(t *testing.T) {
	s := newShop(t)
	paid := s.session(func(r *CreateCheckoutSessionRequest) { r.ExternalID = "order-7" })
	s.pay(paid, "tok-ok", gatewaytest.Approve)
	s.session()

	all, err := s.intents.List(s.asUser(), ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest})
	require.NoError(t, err)
	require.Len(t, all.Items, 2)
	require.Nil(t, all.Next)
	byStatus, err := s.intents.List(s.asUser(), ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Statuses: []store.PaymentIntentStatus{store.PaymentIntentStatusSucceeded}})
	require.NoError(t, err)
	require.Len(t, byStatus.Items, 1)
	byOrder, err := s.intents.List(s.asUser(), ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, ExternalID: "order-7"})
	require.NoError(t, err)
	require.Equal(t, paid.Intent.ID, byOrder.Items[0].ID)
	page, err := s.intents.List(s.asUser(), ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Page: Page{Size: 1}})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Equal(t, &Cursor{At: page.Items[0].CreatedAt, ID: page.Items[0].ID}, page.Next)
	next, err := s.intents.List(s.asUser(), ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Page: Page{Size: 1, Before: page.Next}})
	require.NoError(t, err)
	require.Len(t, next.Items, 1)
	require.NotEqual(t, page.Items[0].ID, next.Items[0].ID)
	require.Nil(t, next.Next)

	sessions, err := s.sessions.List(s.asUser(), ListCheckoutSessionsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest})
	require.NoError(t, err)
	require.Len(t, sessions.Items, 2)
	require.Equal(t, "https://checkout.fidraq.test/c/"+publicid.Encode(publicid.Session, paid.ID), paid.URL)
}

func TestThePaymentRequestLogIsPaged(t *testing.T) {
	s := newShop(t)
	mine := s.session()
	other := s.session()
	log := func(intentID uuid.UUID, url string, at string) {
		_, err := s.db.Pool.Exec(s.ctx, `INSERT INTO gateway_requests (account_id, environment, gateway_id, payment_intent_id, method, url, request_headers, started_at)
			VALUES ($1, 'test', $2, $3, 'PUT', $4, '', $5::timestamptz)`, s.account.ID, s.gateway.ID, intentID, url, at)
		require.NoError(t, err)
	}
	log(mine.Intent.ID, "/first", "2026-01-01T10:00:00Z")
	log(mine.Intent.ID, "/second-a", "2026-01-01T10:00:01Z")
	log(mine.Intent.ID, "/second-b", "2026-01-01T10:00:01Z")
	log(other.Intent.ID, "/someone-else", "2026-01-01T10:00:02Z")

	var urls []string
	page := Page{Size: 1}
	for {
		got, err := s.intents.ListGatewayRequests(s.asUser(), ListGatewayRequestsRequest{IntentID: mine.Intent.ID, Page: page})
		require.NoError(t, err)
		require.Len(t, got.Items, 1)
		urls = append(urls, got.Items[0].URL)
		if got.Next == nil {
			break
		}
		page.Before = got.Next
	}

	require.Len(t, urls, 3)
	require.ElementsMatch(t, []string{"/second-a", "/second-b"}, urls[:2])
	require.Equal(t, "/first", urls[2])
}

func TestPagesNeverSkipRowsMadeAtTheSameMoment(t *testing.T) {
	s := newShop(t)
	made := map[uuid.UUID]bool{}
	for range 3 {
		made[s.session().Intent.ID] = true
	}
	_, err := s.db.Pool.Exec(s.ctx, "UPDATE payment_intents SET created_at = '2026-01-01T10:00:00Z'")
	require.NoError(t, err)
	_, err = s.db.Pool.Exec(s.ctx, "UPDATE checkout_sessions SET created_at = '2026-01-01T10:00:00Z'")
	require.NoError(t, err)

	seen := map[uuid.UUID]bool{}
	page := Page{Size: 1}
	for {
		got, err := s.intents.List(s.asUser(), ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Page: page})
		require.NoError(t, err)
		require.Len(t, got.Items, 1)
		seen[got.Items[0].ID] = true
		if got.Next == nil {
			break
		}
		page.Before = got.Next
	}
	require.Equal(t, made, seen)

	sessions := 0
	page = Page{Size: 1}
	for {
		got, err := s.sessions.List(s.asUser(), ListCheckoutSessionsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Page: page})
		require.NoError(t, err)
		require.Len(t, got.Items, 1)
		require.True(t, made[got.Items[0].Intent.ID])
		sessions++
		if got.Next == nil {
			break
		}
		page.Before = got.Next
	}
	require.Equal(t, 3, sessions)

	links := 0
	for range 3 {
		_, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym"})
		require.NoError(t, err)
	}
	_, err = s.db.Pool.Exec(s.ctx, "UPDATE payment_links SET created_at = '2026-01-01T10:00:00Z'")
	require.NoError(t, err)
	page = Page{Size: 2}
	for {
		got, err := s.links.List(s.asUser(), ListPaymentLinksRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Page: page})
		require.NoError(t, err)
		links += len(got.Items)
		if got.Next == nil {
			break
		}
		page.Before = got.Next
	}
	require.Equal(t, 3, links)
}

func TestPaymentLinks(t *testing.T) {
	s := newShop(t)
	inAnHour := time.Now().Add(time.Hour)
	link, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{
		AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym month", ExpiresAt: &inAnHour,
	})
	require.NoError(t, err)
	visitor := WithCaller(s.ctx, Visitor{})

	shown, err := s.links.Show(visitor, ShowPaymentLinkRequest{ID: link.ID})
	require.NoError(t, err)
	require.Equal(t, LinkPage{ID: link.ID, MerchantName: "Test Account", Amount: 5000, Currency: money.Currency("BHD"), Description: "Gym month", TestMode: true, Available: true, Methods: []gateway.MethodType{gateway.MethodCard}, Form: CustomerForm{Name: AskRequired, Email: AskRequired, Phone: AskOff}}, *shown)
	_, err = s.links.Get(visitor, GetPaymentLinkRequest{ID: link.ID})
	require.ErrorIs(t, err, ErrNotFound)

	opened, err := s.links.Open(visitor, OpenPaymentLinkRequest{ID: link.ID})
	require.NoError(t, err)
	require.Equal(t, link.ID, *opened.LinkID)
	require.Equal(t, "Gym month", opened.Intent.Description)
	require.WithinDuration(t, inAnHour, opened.ExpiresAt, time.Second)
	again, err := s.links.Open(visitor, OpenPaymentLinkRequest{ID: link.ID})
	require.NoError(t, err)
	require.NotEqual(t, opened.ID, again.ID)
	require.Equal(t, succeeded, s.pay(opened, "tok-ok", gatewaytest.Approve).Status)

	fromLink, err := s.sessions.List(s.asUser(), ListCheckoutSessionsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, LinkID: &link.ID})
	require.NoError(t, err)
	require.Len(t, fromLink.Items, 2)
	byIntent, err := s.sessions.List(s.asUser(), ListCheckoutSessionsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, IntentID: &again.Intent.ID})
	require.NoError(t, err)
	require.Len(t, byIntent.Items, 1)
	require.Equal(t, again.ID, byIntent.Items[0].ID, "the session that collects an intent is found from the intent")

	_, err = s.links.Update(s.asUser(), UpdatePaymentLinkRequest{ID: link.ID, IsActive: ptr.To(false)})
	require.NoError(t, err)
	_, err = s.links.Open(visitor, OpenPaymentLinkRequest{ID: link.ID})
	require.ErrorIs(t, err, ErrConflict)
	closed, err := s.links.Show(visitor, ShowPaymentLinkRequest{ID: link.ID})
	require.NoError(t, err)
	require.False(t, closed.Available)
	require.Empty(t, closed.Methods, "a closed link offers nothing to pay with")
	_, err = s.links.Show(s.asUser(), ShowPaymentLinkRequest{ID: link.ID})
	require.ErrorIs(t, err, ErrNotFound)

	_, err = s.links.List(visitor, ListPaymentLinksRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest})
	require.ErrorIs(t, err, ErrNotFound)
	_, err = s.links.Update(visitor, UpdatePaymentLinkRequest{ID: link.ID, IsActive: ptr.To(true)})
	require.ErrorIs(t, err, ErrNotFound)
	links, err := s.links.List(s.asUser(), ListPaymentLinksRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest})
	require.NoError(t, err)
	require.Len(t, links.Items, 1)
}

func TestAnExpiredLinkOpensNothing(t *testing.T) {
	s := newShop(t)
	link, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym"})
	require.NoError(t, err)
	_, err = s.db.Pool.Exec(s.ctx, "UPDATE payment_links SET expires_at = NOW() - interval '1 second' WHERE id = $1", link.ID)
	require.NoError(t, err)

	_, err = s.links.Open(WithCaller(s.ctx, Visitor{}), OpenPaymentLinkRequest{ID: link.ID})

	require.ErrorIs(t, err, ErrConflict)
	past := time.Now().Add(-time.Hour)
	_, err = s.links.Update(s.asUser(), UpdatePaymentLinkRequest{ID: link.ID, ExpiresAt: &past})
	require.ErrorIs(t, err, ErrInvalid)
	_, err = s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}})
	require.ErrorIs(t, err, ErrInvalid)
}

func TestTheReturnURLPointsAtTheCheckout(t *testing.T) {
	c := &core{checkoutURL: "https://checkout.fidraq.test", secrets: testSecrets, events: testEvents{}}
	session, attempt := uuid.New(), uuid.New()

	require.Equal(t,
		"https://checkout.fidraq.test/c/"+publicid.Encode(publicid.Session, session)+"/attempts/"+publicid.Encode(publicid.Attempt, attempt)+"/return",
		c.returnURL(session, attempt))
}

func TestTheCheckoutURLMustBeABase(t *testing.T) {
	for _, good := range []string{"https://checkout.fidraq.com", "https://pay.example.com/", "http://localhost:8080"} {
		_, err := checkoutBase(good)
		require.NoError(t, err, good)
	}
	for _, bad := range []string{"", "checkout.fidraq.com", "ftp://x.y", "https://x.y/?a=1", "https://x.y/#f", "https://user:pw@x.y"} {
		_, err := checkoutBase(bad)
		require.Error(t, err, bad)
	}
	got, err := checkoutBase("https://pay.example.com/")
	require.NoError(t, err)
	require.Equal(t, "https://pay.example.com", got)
}

func TestADeletedAccountTakesNoMorePayments(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	started := s.session()
	a := s.pay(started, "tok-challenge", gatewaytest.ChallengeThenApprove)
	link, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym"})
	require.NoError(t, err)
	_, err = s.db.Pool.Exec(s.ctx, "UPDATE accounts SET deleted_at = NOW() WHERE id = $1", s.account.ID)
	require.NoError(t, err)
	visitor := WithCaller(s.ctx, Visitor{})

	for name, call := range map[string]func() error{
		"view": func() error {
			_, err := s.sessions.View(s.asCustomer(cs), ViewCheckoutSessionRequest{ID: cs.ID})
			return err
		},
		"prepare": func() error {
			_, err := s.sessions.PrepareMethod(s.asCustomer(cs), PrepareMethodRequest{SessionID: cs.ID, Method: gateway.MethodCard})
			return err
		},
		"pay": func() error {
			_, err := s.intents.CreateAttempt(s.asCustomer(cs), s.attemptRequest(cs, "tok"))
			return err
		},
		"continue": func() error {
			_, err := s.intents.ContinueAttempt(s.asCustomer(started), ContinueAttemptRequest{ID: a.ID})
			return err
		},
		"see link": func() error { _, err := s.links.Show(visitor, ShowPaymentLinkRequest{ID: link.ID}); return err },
		"open link": func() error {
			_, err := s.links.Open(visitor, OpenPaymentLinkRequest{ID: link.ID})
			return err
		},
	} {
		require.ErrorIs(t, call(), ErrNotFound, name)
	}
	require.Zero(t, s.fake.Continues(a.ID))
}

func TestADeletedAccountHidesItsPayments(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	link, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym"})
	require.NoError(t, err)
	_, err = s.db.Pool.Exec(s.ctx, "UPDATE accounts SET deleted_at = NOW() WHERE id = $1", s.account.ID)
	require.NoError(t, err)

	_, err = s.intents.Get(s.asUser(), GetPaymentIntentRequest{ID: cs.Intent.ID})
	require.ErrorIs(t, err, ErrNotFound)
	_, err = s.sessions.Get(s.asUser(), GetCheckoutSessionRequest{ID: cs.ID})
	require.ErrorIs(t, err, ErrNotFound)
	_, err = s.links.Get(s.asUser(), GetPaymentLinkRequest{ID: link.ID})
	require.ErrorIs(t, err, ErrNotFound)
	for name, list := range map[string]func() (int, error){
		"intents": func() (int, error) {
			l, err := s.intents.List(s.asUser(), ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest})
			return len(l.Items), err
		},
		"sessions": func() (int, error) {
			l, err := s.sessions.List(s.asUser(), ListCheckoutSessionsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest})
			return len(l.Items), err
		},
		"links": func() (int, error) {
			l, err := s.links.List(s.asUser(), ListPaymentLinksRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest})
			return len(l.Items), err
		},
	} {
		n, err := list()
		require.NoError(t, err, name)
		require.Zero(t, n, name)
	}
}

func TestAConcurrentDoubleClickGetsTheSameAttempt(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	s.fake.WillForToken("tok", gatewaytest.ChallengeThenApprove)
	r := s.attemptRequest(cs, "tok")
	reached, release := s.fake.HoldInspect("tok")
	type result struct {
		a   *CheckoutAttempt
		err error
	}
	slow := make(chan result, 1)
	go func() {
		a, err := s.intents.CreateAttempt(s.asCustomer(cs), r)
		slow <- result{a, err}
	}()
	<-reached

	fast, err := s.intents.CreateAttempt(s.asCustomer(cs), r)
	require.NoError(t, err)
	release()
	late := <-slow

	require.NoError(t, late.err)
	require.Equal(t, fast.ID, late.a.ID)
	require.Equal(t, 1, s.fake.Starts(fast.ID))
	attempts, err := s.intents.ListAttempts(s.asUser(), ListAttemptsRequest{IntentID: cs.Intent.ID})
	require.NoError(t, err)
	require.Len(t, attempts.Items, 1)
}

func TestTakingOverWorksOnlyOnThisPayment(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	other := s.session()
	theirs := s.pay(other, "tok-challenge", gatewaytest.ChallengeThenApprove)
	mine := s.pay(cs, "tok-mine", gatewaytest.ChallengeThenApprove)

	r := s.attemptRequest(cs, "tok-ok")
	r.TakeOver = &theirs.ID
	_, err := s.intents.CreateAttempt(s.asCustomer(cs), r)
	require.ErrorIs(t, err, ErrNotFound)
	still, err := s.intents.GetAttempt(s.asCustomer(other), GetAttemptRequest{ID: theirs.ID})
	require.NoError(t, err)
	require.Equal(t, requiresAction, still.Status)

	_, err = s.db.Pool.Exec(s.ctx, "UPDATE payment_attempts SET status = 'capturing', capturing_at = NOW(), next_action = NULL WHERE id = $1", mine.ID)
	require.NoError(t, err)
	r = s.attemptRequest(cs, "tok-ok")
	r.TakeOver = &mine.ID
	_, err = s.intents.CreateAttempt(s.asCustomer(cs), r)
	var active *ActiveAttemptError
	require.ErrorAs(t, err, &active)
	require.Equal(t, capturing, active.Attempt.Status)
}

func TestALinkChangesOnlyWhatTheMerchantSent(t *testing.T) {
	s := newShop(t)
	inAnHour := time.Now().Add(time.Hour).Truncate(time.Microsecond)
	link, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym", ExpiresAt: &inAnHour})
	require.NoError(t, err)
	update := func(r UpdatePaymentLinkRequest) (*PaymentLink, error) {
		r.ID = link.ID
		return s.links.Update(s.asUser(), r)
	}

	off, err := update(UpdatePaymentLinkRequest{IsActive: ptr.To(false)})
	require.NoError(t, err)
	require.False(t, off.IsActive)
	require.WithinDuration(t, inAnHour, *off.ExpiresAt, 0)

	forever, err := update(UpdatePaymentLinkRequest{ClearExpiry: true})
	require.NoError(t, err)
	require.False(t, forever.IsActive)
	require.Nil(t, forever.ExpiresAt)

	_, err = update(UpdatePaymentLinkRequest{})
	require.ErrorIs(t, err, ErrInvalid)
	_, err = update(UpdatePaymentLinkRequest{ExpiresAt: &inAnHour, ClearExpiry: true})
	require.ErrorIs(t, err, ErrInvalid)

	_, err = s.db.Pool.Exec(s.ctx, "UPDATE payment_links SET is_active = TRUE, expires_at = NOW() - interval '1 minute' WHERE id = $1", link.ID)
	require.NoError(t, err)
	stopped, err := update(UpdatePaymentLinkRequest{IsActive: ptr.To(false)})
	require.NoError(t, err)
	require.False(t, stopped.IsActive)
}

func TestCancelingAnExpiredSessionExpiresIt(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	_, err := s.db.Pool.Exec(s.ctx, "UPDATE checkout_sessions SET expires_at = NOW() - interval '1 minute' WHERE id = $1", cs.ID)
	require.NoError(t, err)

	_, err = s.sessions.Cancel(s.asUser(), CancelCheckoutSessionRequest{ID: cs.ID})

	require.ErrorIs(t, err, ErrConflict)
	row, err := s.q.GetCheckoutSession(s.ctx, cs.ID)
	require.NoError(t, err)
	require.Equal(t, store.CheckoutSessionStatusExpired, row.Status)
	intent, err := s.q.GetPaymentIntent(s.ctx, cs.Intent.ID)
	require.NoError(t, err)
	require.Equal(t, store.PaymentIntentCancellationReasonExpired, ptr.Deref(intent.CancellationReason))
}

func TestAWastedCardCheckIsSkipped(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	s.pay(cs, "tok-challenge", gatewaytest.ChallengeThenApprove)

	_, err := s.intents.CreateAttempt(s.asCustomer(cs), s.attemptRequest(cs, gatewaytest.InvalidToken))

	var active *ActiveAttemptError
	require.ErrorAs(t, err, &active, "the card was checked although the attempt could not be inserted")
}

func TestTheMerchantSeesWhoPaid(t *testing.T) {
	s := newShop(t)
	request := s.session()
	s.fake.WillForToken("tok-declined", gatewaytest.Decline)
	r := s.attemptRequest(request, "tok-declined")
	r.Customer = CustomerDetails{Name: "Wrong", Email: "typo@exampel.com"}
	_, err := s.intents.CreateAttempt(s.asCustomer(request), r)
	require.NoError(t, err)
	s.fake.WillForToken("tok-ok", gatewaytest.Approve)
	r = s.attemptRequest(request, "tok-ok")
	r.Customer = CustomerDetails{Name: "Saleh", Email: "abualbaqa.alrundi@example.com"}
	_, err = s.intents.CreateAttempt(s.asCustomer(request), r)
	require.NoError(t, err)

	link, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym"})
	require.NoError(t, err)
	fromLink, err := s.links.Open(WithCaller(s.ctx, Visitor{}), OpenPaymentLinkRequest{ID: link.ID})
	require.NoError(t, err)
	require.Equal(t, CustomerDetails{}, fromLink.Intent.Payer, "a link's checkout knows nobody until the customer pays")
	s.fake.WillForToken("tok-link", gatewaytest.Decline)
	r = s.attemptRequest(fromLink, "tok-link")
	r.Customer = CustomerDetails{Name: "Ali", Email: "ali@example.com"}
	_, err = s.intents.CreateAttempt(s.asCustomer(fromLink), r)
	require.NoError(t, err)
	unpaid := s.session(func(r *CreateCheckoutSessionRequest) {
		r.Fields = CustomerFields{Email: RequirementOff, Phone: RequirementRequired}
	})
	s.fake.WillForToken("tok-declined", gatewaytest.Decline)
	r = s.attemptRequest(unpaid, "tok-declined")
	r.Customer = CustomerDetails{Name: "Saleh Al-Rundi", Phone: "+966500000008"}
	_, err = s.intents.CreateAttempt(s.asCustomer(unpaid), r)
	require.NoError(t, err)
	r = s.attemptRequest(unpaid, "tok-declined")
	r.Customer = CustomerDetails{Name: "Abu al-Baqa Saleh Al-Rundi", Phone: "+966500000009"}
	_, err = s.intents.CreateAttempt(s.asCustomer(unpaid), r)
	require.NoError(t, err)

	want := map[uuid.UUID]CustomerDetails{
		request.Intent.ID:  {Name: "Saleh", Email: "abualbaqa.alrundi@example.com"},
		fromLink.Intent.ID: {Name: "Ali", Email: "ali@example.com"},
		unpaid.Intent.ID:   {Name: "Abu al-Baqa Saleh Al-Rundi", Phone: "+966500000009"},
	}
	intents, err := s.intents.List(s.asUser(), ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest})
	require.NoError(t, err)
	require.Len(t, intents.Items, 3)
	for _, i := range intents.Items {
		require.Equal(t, want[i.ID], i.Payer, i.ID)
	}
	sessions, err := s.sessions.List(s.asUser(), ListCheckoutSessionsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest})
	require.NoError(t, err)
	require.Len(t, sessions.Items, 3)
	for _, cs := range sessions.Items {
		require.Equal(t, want[cs.Intent.ID], cs.Intent.Payer, cs.ID)
	}
	one, err := s.intents.Get(s.asUser(), GetPaymentIntentRequest{ID: request.Intent.ID})
	require.NoError(t, err)
	require.Equal(t, want[request.Intent.ID], one.Payer)
	require.Equal(t, CustomerDetails{Name: "Abu al-Baqa Saleh Al-Rundi", Phone: "+966500000009"}, s.view(unpaid).Entered)
}

func TestARetryThatMissedTheReplayNeverFreesAKeptKey(t *testing.T) {
	s := newShop(t)
	keyed := func(r *CreateCheckoutSessionRequest) { r.Key = "order-1001" }
	first := s.session(keyed)
	key, err := newIdempotent("order-1001", opCreateSession, make([]byte, 32))
	require.NoError(t, err)
	now, err := s.sessions.c.now(s.ctx)
	require.NoError(t, err)

	err = s.sessions.c.inTx(s.ctx, func(q *store.Queries) error {
		return s.sessions.c.claim(s.ctx, q, s.account.ID, store.EnvironmentTest, *key, uuid.New(), now)
	})
	require.True(t, keyTaken(err), "a retry that looked before the first call committed meets the kept key instead of freeing it: %v", err)
	require.Equal(t, first.ID, s.session(keyed).ID)
}

func TestACreateTakesItsTimeFromItsOwnTransaction(t *testing.T) {
	s := newShop(t)
	tx, err := s.db.Pool.Begin(s.ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(s.ctx) }()
	_, err = tx.Exec(s.ctx, "LOCK TABLE gateways IN ACCESS EXCLUSIVE MODE")
	require.NoError(t, err)

	type made struct {
		session *CheckoutSession
		link    *PaymentLink
		err     error
	}
	done := make(chan made, 2)
	go func() {
		cs, err := s.sessions.Create(s.asUser(), CreateCheckoutSessionRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "1.250", Currency: "BHD"}, Key: "order-1001"})
		done <- made{session: cs, err: err}
	}()
	go func() {
		link, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym", Key: "gym-1001"})
		done <- made{link: link, err: err}
	}()
	s.waitForLockWaits(2)
	var waited time.Time
	require.NoError(t, s.db.Pool.QueryRow(s.ctx, "SELECT NOW()").Scan(&waited))
	require.NoError(t, tx.Commit(s.ctx))

	for range 2 {
		m := <-done
		require.NoError(t, m.err)
		if m.session != nil {
			require.False(t, m.session.CreatedAt.Before(waited), "the session is made at the time its transaction started, not when the request began")
			require.Equal(t, m.session.CreatedAt.Add(sessionLifetime), m.session.ExpiresAt)
		}
	}
	for _, key := range []string{"order-1001", "gym-1001"} {
		var created, expires time.Time
		require.NoError(t, s.db.Pool.QueryRow(s.ctx, "SELECT created_at, expires_at FROM idempotency_keys WHERE key = $1", key).Scan(&created, &expires))
		require.False(t, created.Before(waited), "the key %s is kept from the time its transaction started", key)
		require.Equal(t, created.Add(KeyKept), expires)
	}
}

func TestALinkThatExpiresWhileItsCreateWaitsIsRefused(t *testing.T) {
	s := newShop(t)
	var expires time.Time
	require.NoError(t, s.db.Pool.QueryRow(s.ctx, "SELECT NOW() + interval '300 milliseconds'").Scan(&expires))
	tx, err := s.db.Pool.Begin(s.ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(s.ctx) }()
	_, err = tx.Exec(s.ctx, "LOCK TABLE gateways IN ACCESS EXCLUSIVE MODE")
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() {
		_, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym", ExpiresAt: &expires})
		done <- err
	}()
	s.waitForLockWaits(1)
	require.Eventually(t, func() bool {
		var passed bool
		err := s.db.Pool.QueryRow(s.ctx, "SELECT NOW() > $1", expires).Scan(&passed)
		return err == nil && passed
	}, 10*time.Second, 10*time.Millisecond)
	require.NoError(t, tx.Commit(s.ctx))

	var problem *Error
	require.ErrorAs(t, <-done, &problem)
	require.Equal(t, reason.ExpiryInPast, problem.Reason, "the expiry is checked against the time the link is written")
	var links int
	require.NoError(t, s.db.Pool.QueryRow(s.ctx, "SELECT count(*) FROM payment_links").Scan(&links))
	require.Zero(t, links)
}

func TestAReplayedKeyMustAskForTheSameThing(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	declined := s.pay(cs, "tok-declined", gatewaytest.Decline)
	attempts, err := s.intents.ListAttempts(s.asUser(), ListAttemptsRequest{IntentID: cs.Intent.ID})
	require.NoError(t, err)
	key := attempts.Items[0].ID
	row, err := s.q.GetPaymentAttempt(s.ctx, key)
	require.NoError(t, err)

	again := s.attemptRequest(cs, "tok-declined")
	again.IdempotencyKey = row.IdempotencyKey
	same, err := s.intents.CreateAttempt(s.asCustomer(cs), again)
	require.NoError(t, err)
	require.Equal(t, declined.ID, same.ID)

	for name, change := range map[string]func(*CreateAttemptRequest){
		"another card":    func(r *CreateAttemptRequest) { r.CardToken = "tok-ok" },
		"another email":   func(r *CreateAttemptRequest) { r.Customer.Email = "fahad@example.com" },
		"now a take over": func(r *CreateAttemptRequest) { r.TakeOver = &declined.ID },
	} {
		r := again
		change(&r)
		_, err := s.intents.CreateAttempt(s.asCustomer(cs), r)
		require.ErrorIs(t, err, ErrIdempotencyMismatch, name)
	}
}

func TestNoCardCheckForAPaymentThatCannotStart(t *testing.T) {
	s := newShop(t)
	late := s.session()
	_, err := s.db.Pool.Exec(s.ctx, "UPDATE checkout_sessions SET expires_at = NOW() - interval '1 minute' WHERE id = $1", late.ID)
	require.NoError(t, err)
	_, err = s.intents.CreateAttempt(s.asCustomer(late), s.attemptRequest(late, gatewaytest.InvalidToken))
	require.ErrorIs(t, err, ErrConflict)

	locked := s.session(func(r *CreateCheckoutSessionRequest) {
		r.Customer = CustomerDetails{Name: "Saleh Al-Rundi", Email: "abualbaqa.alrundi@example.com"}
	})
	r := s.attemptRequest(locked, gatewaytest.InvalidToken)
	r.Customer.Email = "other@example.com"
	_, err = s.intents.CreateAttempt(s.asCustomer(locked), r)
	require.ErrorIs(t, err, ErrInvalid)
	requireReason(t, err, reason.FieldLocked)
}

func TestADescriptionMayHaveLines(t *testing.T) {
	s := newShop(t)
	cs := s.session(func(r *CreateCheckoutSessionRequest) { r.Description = "Order 1001\r\n2 x coffee" })
	require.Equal(t, "Order 1001\n2 x coffee", cs.Intent.Description)
	_, err := s.sessions.Create(s.asUser(), CreateCheckoutSessionRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "1.000", Currency: "BHD"}, ExternalID: "order\n1"})
	require.ErrorIs(t, err, ErrInvalid)
}

func TestAGatewayThatStopsTakingTheCurrencyTakesNothing(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	require.NoError(t, s.intents.c.inTx(s.ctx, func(q *store.Queries) error {
		now, err := q.NowAfterLocking(s.ctx)
		require.NoError(t, err)
		lost, err := followCapabilities(s.ctx, q, now, s.gateway, gateway.Capabilities{Currencies: []string{"SAR"}})
		require.Equal(t, []string{"BHD"}, lost.codes)
		return err
	}))

	_, err := s.intents.c.insertAttempt(s.ctx, newAttempt{
		IntentID: cs.Intent.ID, GatewayID: s.gateway.ID, Method: store.PaymentMethodTypeCard,
		PayerIP: netip.MustParseAddr("212.26.0.1"), IdempotencyKey: "k", RequestHash: make([]byte, 32),
	})

	requireReason(t, err, reason.GatewayInactive)
}

func TestTheInsertWaitsForAGatewayBeingSwitchedOff(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	tx, err := s.db.Pool.Begin(s.ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(s.ctx) }()
	_, err = lockGateways(s.ctx, s.q.WithTx(tx), s.gateway)
	require.NoError(t, err)
	_, err = s.q.WithTx(tx).UnrouteGateway(s.ctx, s.gateway.ID)
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() {
		_, err := s.intents.c.insertAttempt(s.ctx, newAttempt{
			IntentID: cs.Intent.ID, GatewayID: s.gateway.ID, Method: store.PaymentMethodTypeCard,
			PayerIP: netip.MustParseAddr("212.26.0.1"), IdempotencyKey: "k", RequestHash: make([]byte, 32),
		})
		done <- err
	}()
	s.waitForLockWaits(1)
	require.NoError(t, tx.Commit(s.ctx))

	require.ErrorIs(t, <-done, ErrConflict)
}

func TestALinkSwitchedOffWhileOpeningOpensNothing(t *testing.T) {
	s := newShop(t)
	link, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym"})
	require.NoError(t, err)
	tx, err := s.db.Pool.Begin(s.ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(s.ctx) }()
	_, err = s.q.WithTx(tx).UpdatePaymentLink(s.ctx, store.UpdatePaymentLinkParams{ID: link.ID, IsActive: false, UpdatedAt: link.UpdatedAt})
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() {
		_, err := s.links.Open(WithCaller(s.ctx, Visitor{}), OpenPaymentLinkRequest{ID: link.ID})
		done <- err
	}()
	s.waitForLockWaits(1)
	require.NoError(t, tx.Commit(s.ctx))

	require.ErrorIs(t, <-done, ErrConflict)
	sessions, err := s.sessions.List(s.asUser(), ListCheckoutSessionsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, LinkID: &link.ID})
	require.NoError(t, err)
	require.Empty(t, sessions.Items)
}

func TestTheSameKeyRacingOnTwoPaymentsIsRefused(t *testing.T) {
	s := newShop(t)
	first := s.session()
	second := s.session()
	s.fake.WillForToken("tok-a", gatewaytest.Approve)
	s.fake.WillForToken("tok-b", gatewaytest.Approve)
	a := s.attemptRequest(first, "tok-a")
	b := s.attemptRequest(second, "tok-b")
	b.IdempotencyKey = a.IdempotencyKey
	reached, release := s.fake.HoldInspect("tok-b")
	done := make(chan error, 1)
	go func() {
		_, err := s.intents.CreateAttempt(s.asCustomer(second), b)
		done <- err
	}()
	<-reached

	_, err := s.intents.CreateAttempt(s.asCustomer(first), a)
	require.NoError(t, err)
	release()

	require.ErrorIs(t, <-done, ErrIdempotencyMismatch)
}

func (s *shop) waitForLockWaits(callers int) {
	s.t.Helper()
	require.Eventually(s.t, func() bool {
		var waiting int
		err := s.db.Pool.QueryRow(s.ctx, "SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()").Scan(&waiting)
		return err == nil && waiting >= callers
	}, 10*time.Second, 10*time.Millisecond)
}

func TestTheMerchantReadsASession(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	s.fake.WillForToken("tok-ok", gatewaytest.Approve)
	r := s.attemptRequest(cs, "tok-ok")
	r.Customer = CustomerDetails{Name: "Saleh Al-Rundi", Email: "abualbaqa.alrundi@example.com"}
	_, err := s.intents.CreateAttempt(s.asCustomer(cs), r)
	require.NoError(t, err)

	got, err := s.sessions.Get(s.asUser(), GetCheckoutSessionRequest{ID: cs.ID})
	require.NoError(t, err)
	require.Equal(t, store.CheckoutSessionStatusComplete, got.Status)
	require.Equal(t, "abualbaqa.alrundi@example.com", got.Intent.Payer.Email)
	require.Equal(t, "https://checkout.fidraq.test/c/"+publicid.Encode(publicid.Session, cs.ID), got.URL)

	late := s.session()
	_, err = s.db.Pool.Exec(s.ctx, "UPDATE checkout_sessions SET expires_at = NOW() - interval '1 second' WHERE id = $1", late.ID)
	require.NoError(t, err)
	got, err = s.sessions.Get(s.asUser(), GetCheckoutSessionRequest{ID: late.ID})
	require.NoError(t, err)
	require.Equal(t, store.CheckoutSessionStatusExpired, got.Status)

	link, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym"})
	require.NoError(t, err)
	require.Equal(t, "https://checkout.fidraq.test/l/"+publicid.Encode(publicid.Link, link.ID), link.URL)
}

func requireReason(t *testing.T, err error, want reason.Reason) {
	t.Helper()
	var problem *Error
	require.ErrorAs(t, err, &problem)
	require.Equal(t, want, problem.Reason, err.Error())
}

func TestEachCurrencyIsPaidThroughItsGatewayWithItsOwnDecimals(t *testing.T) {
	s := newShop(t)
	gulf := s.activeGateway(`{"card_brands":["mastercard"],"currencies":["SAR","JPY","KWD"]}`)
	for _, c := range []struct {
		money   Money
		minor   money.MinorAmount
		shown   string
		gateway uuid.UUID
	}{
		{Money{Amount: "12.50", Currency: "SAR"}, 1250, "12.50", gulf.ID},
		{Money{Amount: "1500", Currency: "JPY"}, 1500, "1500", gulf.ID},
		{Money{Amount: "0.001", Currency: "KWD"}, 1, "0.001", gulf.ID},
		{Money{Amount: "1.250", Currency: "BHD"}, 1250, "1.250", s.gateway.ID},
	} {
		cs := s.session(func(r *CreateCheckoutSessionRequest) { r.Money = c.money })
		require.Equal(t, c.minor, cs.Intent.Amount, c.money.Currency)
		shown, err := cs.Intent.Amount.Format(cs.Intent.Currency)
		require.NoError(t, err)
		require.Equal(t, c.shown, shown)

		token := "tok-" + c.money.Currency
		a := s.pay(cs, token, gatewaytest.Approve)
		require.Equal(t, succeeded, a.Status, c.money.Currency)
		sent := s.fake.Sent(a.ID)
		require.NotEmpty(t, sent)
		for _, call := range sent {
			require.Equal(t, c.minor, call.AmountMinor, c.money.Currency)
			require.Equal(t, money.Currency(c.money.Currency), call.Currency)
		}
		attempts, err := s.intents.ListAttempts(s.asUser(), ListAttemptsRequest{IntentID: cs.Intent.ID})
		require.NoError(t, err)
		require.Equal(t, c.gateway, attempts.Items[0].GatewayID, "%s goes through the gateway it is routed to", c.money.Currency)
	}

	_, err := s.sessions.Create(s.asUser(), CreateCheckoutSessionRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "1.5", Currency: "JPY"}})
	require.ErrorIs(t, err, ErrInvalid)
	_, err = s.sessions.Create(s.asUser(), CreateCheckoutSessionRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "1.00", Currency: "USD"}})
	require.ErrorIs(t, err, ErrInvalid)
}

func TestACreateRefusesAnAmountWithoutEveryMinorDigit(t *testing.T) {
	s := newShop(t)
	s.activeGateway(`{"card_brands":["mastercard"],"currencies":["SAR","JPY"]}`)
	for _, c := range []struct {
		money    Money
		expected string
	}{
		{Money{Amount: "1500", Currency: "SAR"}, "1500.00"},
		{Money{Amount: "1500.5", Currency: "SAR"}, "1500.50"},
		{Money{Amount: "15", Currency: "BHD"}, "15.000"},
		{Money{Amount: "15.00", Currency: "BHD"}, "15.000"},
		{Money{Amount: "15.0000", Currency: "BHD"}, "15.000"},
		{Money{Amount: "1500.0", Currency: "JPY"}, "1500"},
	} {
		for name, create := range map[string]func() error{
			"session": func() error {
				_, err := s.sessions.Create(s.asUser(), CreateCheckoutSessionRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: c.money})
				return err
			},
			"link": func() error {
				_, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: c.money, Description: "Gym month"})
				return err
			},
		} {
			err := create()
			var problem *Error
			require.ErrorAs(t, err, &problem, "%s %s %s", name, c.money.Amount, c.money.Currency)
			require.ErrorIs(t, err, ErrInvalid)
			require.Equal(t, reason.AmountNeedsMinorDigits, problem.Reason)
			require.Equal(t, []string{"amount"}, problem.Fields)
			require.Equal(t, reason.Params{"currency": c.money.Currency, "expected": c.expected}, problem.Params)
		}
	}
	var none int
	require.NoError(t, s.db.Pool.QueryRow(s.ctx, "SELECT count(*) FROM payment_intents").Scan(&none))
	require.Zero(t, none, "a refused amount charges nobody")

	for _, exact := range []Money{{Amount: "1500.00", Currency: "SAR"}, {Amount: "15.000", Currency: "BHD"}, {Amount: "1500", Currency: "JPY"}} {
		_, err := s.sessions.Create(s.asUser(), CreateCheckoutSessionRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: exact})
		require.NoError(t, err, "%s %s", exact.Amount, exact.Currency)
	}
}

func TestACustomerReachesASessionOnlyWithItsAccountsKeyInItsMode(t *testing.T) {
	s := newShop(t)
	cs := s.session()
	other := s.seed.Account()
	view := func(key CustomerKey) (*CheckoutView, error) {
		return s.sessions.View(WithCaller(s.ctx, Customer{SessionID: cs.ID, Key: key}), ViewCheckoutSessionRequest{ID: cs.ID})
	}
	own := PublishableKey{AccountID: s.account.ID, Environment: store.EnvironmentTest}

	got, err := view(own)
	require.NoError(t, err)
	require.Equal(t, own, got.Key, "the view names the key that opens it, for Fidraq's own hosted page")
	_, err = view(OwnPage{})
	require.NoError(t, err, "Fidraq's own pages are opened by their address")

	for name, c := range map[string]struct {
		key  CustomerKey
		want reason.Reason
	}{
		"no key at all, as a caller built without one": {nil, reason.PublishableKeyRequired},
		"another account's key":                        {PublishableKey{AccountID: other.ID, Environment: store.EnvironmentTest}, reason.PublishableKeyInvalid},
		"the account's key in the other mode":          {PublishableKey{AccountID: s.account.ID, Environment: store.EnvironmentLive}, reason.PublishableKeyWrongMode},
		"another account's key in the other mode":      {PublishableKey{AccountID: other.ID, Environment: store.EnvironmentLive}, reason.PublishableKeyInvalid},
	} {
		_, err := view(c.key)
		require.ErrorIs(t, err, ErrUnauthenticated, name)
		requireReason(t, err, c.want)
	}

	_, err = s.intents.CreateAttempt(WithCaller(s.ctx, Customer{SessionID: cs.ID, Key: PublishableKey{AccountID: s.account.ID, Environment: store.EnvironmentLive}}), s.attemptRequest(cs, "tok-ok"))
	requireReason(t, err, reason.PublishableKeyWrongMode)
	require.Zero(t, s.fake.Prepares(), "a refused key never reaches the gateway")
	attempts, err := s.q.ListPaymentAttempts(s.ctx, cs.Intent.ID)
	require.NoError(t, err)
	require.Empty(t, attempts, "and starts no attempt")
}
