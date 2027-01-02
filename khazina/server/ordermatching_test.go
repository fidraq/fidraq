package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"

	developerpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
)

func shopSession(key string, metadata map[string]string) *paymentspbv1.CreateCheckoutSessionRequest {
	return &paymentspbv1.CreateCheckoutSessionRequest{Amount: "4.250", CurrencyCode: "BHD", Description: "Order 1042", Ttl: durationpb.New(time.Hour), Metadata: metadata, IdempotencyKey: key}
}

func TestMetadataTravelsWithThePayment(t *testing.T) {
	a := newAPI(t, 100)
	srv := a.server()
	as := withKey(a.ctx, a.key(developerpbv1.Environment_TEST))

	cs, err := srv.sessions.CreateCheckoutSession(as, shopSession("", map[string]string{"order_id": "1042", "customer": "صالح"}))
	require.NoError(t, err)
	require.Equal(t, map[string]string{"order_id": "1042", "customer": "صالح"}, cs.PaymentIntent.Metadata)
	intent, err := srv.intents.GetPaymentIntent(as, &paymentspbv1.GetPaymentIntentRequest{PaymentIntentId: cs.PaymentIntent.Id})
	require.NoError(t, err)
	require.Equal(t, "1042", intent.Metadata["order_id"], "the session's metadata lives on its payment intent")

	plain, err := srv.sessions.CreateCheckoutSession(as, shopSession("", nil))
	require.NoError(t, err)
	require.Empty(t, plain.PaymentIntent.Metadata)

	link, err := srv.links.CreatePaymentLink(as, &paymentspbv1.CreatePaymentLinkRequest{Amount: "5.000", CurrencyCode: "BHD", Description: "Gym month", Metadata: map[string]string{"plan": "monthly"}})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"plan": "monthly"}, link.Metadata)
	got, opened := a.openLink("/l/"+link.Id, nil)
	require.Equal(t, http.StatusOK, got.status)
	session, err := srv.sessions.GetCheckoutSession(as, &paymentspbv1.GetCheckoutSessionRequest{CheckoutSessionId: opened["sessionId"]})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"plan": "monthly"}, session.PaymentIntent.Metadata, "a link copies its metadata onto every payment it makes")
}

func TestMetadataHasLimits(t *testing.T) {
	a := newAPI(t, 100)
	as := withKey(a.ctx, a.key(developerpbv1.Environment_TEST))
	many := map[string]string{}
	for i := range 21 {
		many[string(rune('a'+i))] = "x"
	}
	for name, c := range map[string]struct {
		metadata map[string]string
		reason   string
	}{
		"21 keys":                  {many, "METADATA_TOO_MANY"},
		"an empty key":             {map[string]string{"": "x"}, "METADATA_KEY_INVALID"},
		"a 41-character key":       {map[string]string{strings.Repeat("k", 41): "x"}, "METADATA_KEY_INVALID"},
		"a key on two lines":       {map[string]string{"a\nb": "x"}, "METADATA_KEY_INVALID"},
		"a 501-character value":    {map[string]string{"k": strings.Repeat("v", 501)}, "METADATA_VALUE_INVALID"},
		"a value with a bidi mark": {map[string]string{"k": "a\u202eb"}, "METADATA_VALUE_INVALID"},
	} {
		_, err := a.server().sessions.CreateCheckoutSession(as, shopSession("", c.metadata))
		require.Equal(t, c.reason, explain(t, err).reason, name)
	}
	edge := map[string]string{strings.Repeat("k", 40): strings.Repeat("ب", 500)}
	for i := range 19 {
		edge[string(rune('a'+i))] = ""
	}
	_, err := a.server().sessions.CreateCheckoutSession(as, shopSession("", edge))
	require.NoError(t, err, "20 keys of 40 characters and values of 500, counted in characters, not bytes")
}

func TestARetriedCreateReturnsWhatTheFirstOneMade(t *testing.T) {
	a := newAPI(t, 100)
	srv := a.server()
	as := withKey(a.ctx, a.key(developerpbv1.Environment_TEST))
	key := uuid.NewString()

	first, err := srv.sessions.CreateCheckoutSession(as, shopSession(key, map[string]string{"order_id": "1042"}))
	require.NoError(t, err)
	again, err := srv.sessions.CreateCheckoutSession(as, shopSession(key, map[string]string{"order_id": "1042"}))
	require.NoError(t, err)
	require.Equal(t, first.Id, again.Id)
	require.Equal(t, first.PaymentIntent.Id, again.PaymentIntent.Id)

	_, err = srv.sessions.CreateCheckoutSession(as, shopSession(key, map[string]string{"order_id": "1043"}))
	require.Equal(t, "IDEMPOTENCY_KEY_REUSED", explain(t, err).reason, "the same key for a different order is refused")
	_, err = srv.sessions.CreateCheckoutSession(as, shopSession("not-a-uuid", nil))
	require.Equal(t, "FIELD_PATTERN", explain(t, err).reason)

	other, err := srv.sessions.CreateCheckoutSession(withKey(a.ctx, a.key(developerpbv1.Environment_LIVE)), shopSession(key, map[string]string{"order_id": "1042"}))
	if err == nil {
		require.NotEqual(t, first.Id, other.Id, "keys are kept per account and mode")
	} else {
		require.NotEqual(t, "IDEMPOTENCY_KEY_REUSED", explain(t, err).reason, "keys are kept per account and mode")
	}

	linkKey := uuid.NewString()
	link := &paymentspbv1.CreatePaymentLinkRequest{Amount: "5.000", CurrencyCode: "BHD", Description: "Gym month", IdempotencyKey: linkKey}
	madeLink, err := srv.links.CreatePaymentLink(as, link)
	require.NoError(t, err)
	againLink, err := srv.links.CreatePaymentLink(as, link)
	require.NoError(t, err)
	require.Equal(t, madeLink.Id, againLink.Id)
	link.Amount = "6.000"
	_, err = srv.links.CreatePaymentLink(as, link)
	require.Equal(t, "IDEMPOTENCY_KEY_REUSED", explain(t, err).reason)

	listed, err := srv.sessions.ListCheckoutSessions(as, &paymentspbv1.ListCheckoutSessionsRequest{})
	require.NoError(t, err)
	require.Len(t, listed.CheckoutSessions, 1, "only one session was ever made")
}

func TestRacingRetriesMakeOneSession(t *testing.T) {
	a := newAPI(t, 100)
	srv := a.server()
	secret := a.key(developerpbv1.Environment_TEST)
	key := uuid.NewString()

	const tries = 8
	ids := make([]string, tries)
	errs := make([]error, tries)
	a.raceBehind(tries, func(tx pgx.Tx) {
		_, err := tx.Exec(a.ctx, "INSERT INTO idempotency_keys (account_id, environment, key, operation, request_hash, resource_id, created_at, expires_at) VALUES ($1, 'test', $2, 'checkout_session.create', $3, $4, now(), now() + interval '1 day')", a.account.ID, key, make([]byte, 32), uuid.New())
		require.NoError(t, err)
	}, func(i int) {
		cs, err := srv.sessions.CreateCheckoutSession(withKey(a.ctx, secret), shopSession(key, nil))
		errs[i] = err
		if err == nil {
			ids[i] = cs.Id
		}
	})
	for i := range tries {
		require.NoError(t, errs[i])
		require.Equal(t, ids[0], ids[i], "retries that all reached a new key at once still make one session")
	}
	var sessions int
	require.NoError(t, a.db.QueryRow(a.ctx, "SELECT count(*) FROM checkout_sessions").Scan(&sessions))
	require.Equal(t, 1, sessions)
}

func TestRacingRetriesMakeOneLink(t *testing.T) {
	a := newAPI(t, 100)
	srv := a.server()
	secret := a.key(developerpbv1.Environment_TEST)
	key := uuid.NewString()

	const tries = 8
	ids := make([]string, tries)
	errs := make([]error, tries)
	a.raceBehind(tries, func(tx pgx.Tx) {
		_, err := tx.Exec(a.ctx, "INSERT INTO idempotency_keys (account_id, environment, key, operation, request_hash, resource_id, created_at, expires_at) VALUES ($1, 'test', $2, 'payment_link.create', $3, $4, now(), now() + interval '1 day')", a.account.ID, key, make([]byte, 32), uuid.New())
		require.NoError(t, err)
	}, func(i int) {
		link, err := srv.links.CreatePaymentLink(withKey(a.ctx, secret), &paymentspbv1.CreatePaymentLinkRequest{Amount: "5.000", CurrencyCode: "BHD", Description: "Gym month", IdempotencyKey: key})
		errs[i] = err
		if err == nil {
			ids[i] = link.Id
		}
	})
	for i := range tries {
		require.NoError(t, errs[i])
		require.Equal(t, ids[0], ids[i], "retries that all reached a new key at once still make one link")
	}
	var links int
	require.NoError(t, a.db.QueryRow(a.ctx, "SELECT count(*) FROM payment_links").Scan(&links))
	require.Equal(t, 1, links)
}

func TestTheHostedPageSendsTheCustomerBackToTheShop(t *testing.T) {
	a := newAPI(t, 100)
	srv := a.server()
	as := withKey(a.ctx, a.key(developerpbv1.Environment_TEST))
	req := shopSession("", nil)
	req.ReturnUrl = "https://shop.example/orders/{CHECKOUT_SESSION_ID}"
	cs, err := srv.sessions.CreateCheckoutSession(as, req)
	require.NoError(t, err)
	require.Equal(t, req.ReturnUrl, cs.ReturnUrl)
	require.NotEmpty(t, cs.Url)

	page := a.visit(http.MethodGet, "/c/"+cs.Id, nil, nil)
	require.Equal(t, http.StatusOK, page.status)
	back := "https://shop.example/orders/" + cs.Id
	require.Contains(t, page.body, `href="`+back+`"`, "the business name links back to the shop")
	require.Equal(t, back, page.data(t)["returnUrl"], "after paying, the page sends the customer to the shop with the session's id")

	plain, err := srv.sessions.CreateCheckoutSession(as, shopSession("", nil))
	require.NoError(t, err)
	without := a.visit(http.MethodGet, "/c/"+plain.Id, nil, nil)
	require.NotContains(t, without.body, `class="business-name back"`)
	require.Nil(t, without.data(t)["returnUrl"], "without a return_url the page keeps its own paid screen")
}
