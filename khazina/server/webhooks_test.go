package server

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	developerpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1"
	paymentspbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/payments/v1"
)

func (a *api) endpoint(url string, types ...string) *developerpbv1.WebhookEndpoint {
	a.t.Helper()
	e, err := a.server().webhooks.CreateWebhookEndpoint(a.asMerchant(), &developerpbv1.CreateWebhookEndpointRequest{
		AccountId: a.accountID(), Environment: developerpbv1.Environment_ENVIRONMENT_TEST,
		WebhookEndpoint: &developerpbv1.WebhookEndpoint{Url: url, EventTypes: types},
	})
	require.NoError(a.t, err)
	return e
}

func (a *api) deliveryJobs() int {
	a.t.Helper()
	var n int
	require.NoError(a.t, a.db.QueryRow(a.ctx, "SELECT count(*) FROM river.river_job WHERE kind = 'webhooks.deliver'").Scan(&n))
	return n
}

func TestAPaymentIsSentToEveryEndpointThatListensAndListedForCatchUp(t *testing.T) {
	a := newAPI(t, 100)
	srv := a.server()
	shop := a.endpoint("https://shop.example/hooks", "payment_intent.succeeded", "checkout_session.completed")
	require.True(t, strings.HasPrefix(shop.Id, "we_"))
	require.True(t, strings.HasPrefix(shop.Secret, "whsec_"), "the secret is shown when the endpoint is made")
	other := a.endpoint("https://shop.example/expired", "checkout_session.expired")

	cs := a.session()
	a.pay(cs, "tok-approve", gatewaytest.Approve)

	as := withKey(a.ctx, a.key(developerpbv1.Environment_ENVIRONMENT_TEST))
	all, err := srv.events.ListEvents(as, &paymentspbv1.ListEventsRequest{})
	require.NoError(t, err)
	require.Len(t, all.Events, 2)
	require.False(t, all.HasMore)
	paid, completed := all.Events[0], all.Events[1]
	require.Equal(t, "payment_intent.succeeded", paid.Type)
	require.Equal(t, paymentspbv1.PaymentIntent_STATE_SUCCEEDED, paid.GetPaymentIntent().State)
	require.Equal(t, "faisal@example.com", paid.GetPaymentIntent().Payer.Email)
	require.Equal(t, "checkout_session.completed", completed.Type)
	require.Equal(t, paymentspbv1.CheckoutSession_STATE_COMPLETE, completed.GetCheckoutSession().State)
	require.Empty(t, completed.GetCheckoutSession().ClientSecret, "events never carry the secret that drives the checkout")
	require.Equal(t, paymentspbv1.PaymentIntent_STATE_SUCCEEDED, completed.GetCheckoutSession().PaymentIntent.State)

	one, err := srv.events.GetEvent(as, &paymentspbv1.GetEventRequest{EventId: paid.Id})
	require.NoError(t, err)
	require.Equal(t, paid.Id, one.Id)

	first, err := srv.events.ListEvents(as, &paymentspbv1.ListEventsRequest{PageSize: 1})
	require.NoError(t, err)
	require.True(t, first.HasMore)
	rest, err := srv.events.ListEvents(as, &paymentspbv1.ListEventsRequest{AfterEventId: first.Events[0].Id})
	require.NoError(t, err)
	require.Equal(t, []string{completed.Id}, []string{rest.Events[0].Id}, "catch-up continues after the last event the shop has")

	deliveries, err := srv.webhooks.ListWebhookDeliveries(a.asMerchant(), &developerpbv1.ListWebhookDeliveriesRequest{WebhookEndpointId: shop.Id})
	require.NoError(t, err)
	require.Len(t, deliveries.WebhookDeliveries, 2)
	for _, d := range deliveries.WebhookDeliveries {
		require.Equal(t, developerpbv1.WebhookDelivery_STATE_PENDING, d.State)
	}
	none, err := srv.webhooks.ListWebhookDeliveries(a.asMerchant(), &developerpbv1.ListWebhookDeliveriesRequest{WebhookEndpointId: other.Id})
	require.NoError(t, err)
	require.Empty(t, none.WebhookDeliveries, "an endpoint gets only the events it listens to")
	require.Equal(t, 2, a.deliveryJobs(), "deliveries are queued in the payment's own transaction")

	resent, err := srv.webhooks.ResendWebhookEvent(a.asMerchant(), &developerpbv1.ResendWebhookEventRequest{WebhookEndpointId: shop.Id, EventId: paid.Id})
	require.NoError(t, err)
	require.Equal(t, paid.Id, resent.EventId, "a resend carries the same webhook-id")
	_, err = srv.webhooks.ResendWebhookEvent(a.asMerchant(), &developerpbv1.ResendWebhookEventRequest{WebhookEndpointId: other.Id, EventId: paid.Id})
	require.Equal(t, "NOT_FOUND", explain(t, err).reason, "only an event the endpoint got can be resent to it")

	got, err := srv.webhooks.GetWebhookEndpoint(a.asMerchant(), &developerpbv1.GetWebhookEndpointRequest{WebhookEndpointId: shop.Id})
	require.NoError(t, err)
	require.Empty(t, got.Secret)
	revealed, err := srv.webhooks.RevealWebhookSecret(a.asMerchant(), &developerpbv1.RevealWebhookSecretRequest{WebhookEndpointId: shop.Id})
	require.NoError(t, err)
	require.Equal(t, shop.Secret, revealed.Secret)
}

func TestACanceledSessionAndItsIntentSendTheirEvents(t *testing.T) {
	a := newAPI(t, 100)
	cs := a.session()
	_, err := a.sessions.CancelCheckoutSession(a.asMerchant(), &paymentspbv1.CancelCheckoutSessionRequest{CheckoutSessionId: cs.Id})
	require.NoError(t, err)
	list, err := a.server().events.ListEvents(withKey(a.ctx, a.key(developerpbv1.Environment_ENVIRONMENT_TEST)), &paymentspbv1.ListEventsRequest{})
	require.NoError(t, err)
	var types []string
	for _, e := range list.Events {
		types = append(types, e.Type)
	}
	require.Equal(t, []string{"payment_intent.canceled", "checkout_session.canceled"}, types)
}

func TestWebhookAddressesMustBePublicHTTPS(t *testing.T) {
	a := newAPI(t, 100)
	for url, want := range map[string]string{
		"http://shop.example/hooks":       "WEBHOOK_URL_INVALID",
		"https://localhost/hooks":         "WEBHOOK_URL_NOT_PUBLIC",
		"https://10.0.0.7/hooks":          "WEBHOOK_URL_NOT_PUBLIC",
		"https://169.254.169.254/latest":  "WEBHOOK_URL_NOT_PUBLIC",
		"https://[::1]/hooks":             "WEBHOOK_URL_NOT_PUBLIC",
		"https://intranet/hooks":          "WEBHOOK_URL_NOT_PUBLIC",
		"https://user:pass@shop.example/": "WEBHOOK_URL_INVALID",
	} {
		_, err := a.server().webhooks.CreateWebhookEndpoint(a.asMerchant(), &developerpbv1.CreateWebhookEndpointRequest{
			AccountId: a.accountID(), Environment: developerpbv1.Environment_ENVIRONMENT_TEST,
			WebhookEndpoint: &developerpbv1.WebhookEndpoint{Url: url, EventTypes: []string{"payment_intent.succeeded"}},
		})
		require.Equal(t, want, explain(t, err).reason, url)
	}
	_, err := a.server().webhooks.CreateWebhookEndpoint(a.asMerchant(), &developerpbv1.CreateWebhookEndpointRequest{
		AccountId: a.accountID(), Environment: developerpbv1.Environment_ENVIRONMENT_TEST,
		WebhookEndpoint: &developerpbv1.WebhookEndpoint{Url: "https://shop.example/hooks", EventTypes: []string{"charge.succeeded"}},
	})
	require.Equal(t, "WEBHOOK_EVENT_TYPE_UNKNOWN", explain(t, err).reason)
}

func TestAnAccountHasAtMostSixteenEndpointsPerMode(t *testing.T) {
	a := newAPI(t, 100)
	for range 16 {
		a.endpoint("https://shop.example/hooks", "payment_intent.succeeded")
	}
	_, err := a.server().webhooks.CreateWebhookEndpoint(a.asMerchant(), &developerpbv1.CreateWebhookEndpointRequest{
		AccountId: a.accountID(), Environment: developerpbv1.Environment_ENVIRONMENT_TEST,
		WebhookEndpoint: &developerpbv1.WebhookEndpoint{Url: "https://shop.example/hooks", EventTypes: []string{"payment_intent.succeeded"}},
	})
	require.Equal(t, "WEBHOOK_ENDPOINTS_EXHAUSTED", explain(t, err).reason)
	_, err = a.server().webhooks.CreateWebhookEndpoint(a.asMerchant(), &developerpbv1.CreateWebhookEndpointRequest{
		AccountId: a.accountID(), Environment: developerpbv1.Environment_ENVIRONMENT_LIVE,
		WebhookEndpoint: &developerpbv1.WebhookEndpoint{Url: "https://shop.example/hooks", EventTypes: []string{"payment_intent.succeeded"}},
	})
	require.NoError(t, err, "live mode has its own sixteen")
}

func TestOnlyOwnersAndAdminsManageWebhooks(t *testing.T) {
	a := newAPI(t, 100)
	shop := a.endpoint("https://shop.example/hooks", "payment_intent.succeeded")
	member := a.as(a.signIn("member@example.com"))
	a.join("member@example.com", a.account.OrganizationID, "member")
	_, err := a.server().webhooks.RevealWebhookSecret(member, &developerpbv1.RevealWebhookSecretRequest{WebhookEndpointId: shop.Id})
	require.Equal(t, "ROLE_NOT_ALLOWED", explain(t, err).reason)
	_, err = a.server().webhooks.ListWebhookEndpoints(member, &developerpbv1.ListWebhookEndpointsRequest{AccountId: a.accountID(), Environment: developerpbv1.Environment_ENVIRONMENT_TEST})
	require.Equal(t, "ROLE_NOT_ALLOWED", explain(t, err).reason)
	_, err = a.server().webhooks.RevealWebhookSecret(a.stranger(), &developerpbv1.RevealWebhookSecretRequest{WebhookEndpointId: shop.Id})
	require.Equal(t, "NOT_FOUND", explain(t, err).reason, "another organization's endpoint doesn't exist for you")
}

func TestTurningAnEndpointBackOnStartsItAfresh(t *testing.T) {
	a := newAPI(t, 100)
	shop := a.endpoint("https://shop.example/hooks", "payment_intent.succeeded")
	id, err := publicid.Decode(publicid.Endpoint, shop.Id)
	require.NoError(t, err)
	now, err := a.q.Now(a.ctx)
	require.NoError(t, err)
	require.NoError(t, a.q.SetEndpointFailing(a.ctx, store.SetEndpointFailingParams{ID: id, FailingSince: &now}))
	failing, err := a.server().webhooks.GetWebhookEndpoint(a.asMerchant(), &developerpbv1.GetWebhookEndpointRequest{WebhookEndpointId: shop.Id})
	require.NoError(t, err)
	require.True(t, now.Add(72*time.Hour).Equal(failing.TurnOffTime.AsTime()), "the dashboard shows the turn-off time Fidraq decides")
	list, err := a.server().webhooks.ListWebhookEndpoints(a.asMerchant(), &developerpbv1.ListWebhookEndpointsRequest{AccountId: a.accountID(), Environment: developerpbv1.Environment_ENVIRONMENT_TEST})
	require.NoError(t, err)
	require.EqualValues(t, 16, list.MaxWebhookEndpoints)
	require.NoError(t, a.q.DisableEndpoint(a.ctx, store.DisableEndpointParams{ID: id, DisabledAt: &now}))

	off, err := a.server().webhooks.GetWebhookEndpoint(a.asMerchant(), &developerpbv1.GetWebhookEndpointRequest{WebhookEndpointId: shop.Id})
	require.NoError(t, err)
	require.False(t, off.Enabled)
	require.NotNil(t, off.DisableTime)
	require.Nil(t, off.TurnOffTime, "an endpoint already off has no turn-off time")

	on, err := a.server().webhooks.UpdateWebhookEndpoint(a.asMerchant(), &developerpbv1.UpdateWebhookEndpointRequest{
		WebhookEndpointId: shop.Id, WebhookEndpoint: &developerpbv1.WebhookEndpoint{Enabled: true}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"enabled"}},
	})
	require.NoError(t, err)
	require.True(t, on.Enabled)
	require.Nil(t, on.DisableTime)
	require.Nil(t, on.FirstFailureTime)
	require.Equal(t, "https://shop.example/hooks", on.Url, "fields left out of the mask stay as they were")
}

func TestAKeyReadsOnlyItsOwnEvents(t *testing.T) {
	a := newAPI(t, 100)
	cs := a.session()
	a.pay(cs, "tok-approve", gatewaytest.Approve)
	mine, err := a.server().events.ListEvents(withKey(a.ctx, a.key(developerpbv1.Environment_ENVIRONMENT_TEST)), &paymentspbv1.ListEventsRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, mine.Events)
	evt := mine.Events[0].Id

	live := withKey(a.ctx, a.key(developerpbv1.Environment_ENVIRONMENT_LIVE))
	_, err = a.server().events.GetEvent(live, &paymentspbv1.GetEventRequest{EventId: evt})
	require.Equal(t, "NOT_FOUND", explain(t, err).reason, "a live key never sees test events")
	_, err = a.server().events.ListEvents(live, &paymentspbv1.ListEventsRequest{AfterEventId: evt})
	require.Equal(t, "EVENT_TOO_OLD", explain(t, err).reason)

	b := newAPI(t, 100)
	theirs := withKey(b.ctx, b.key(developerpbv1.Environment_ENVIRONMENT_TEST))
	_, err = b.server().events.GetEvent(theirs, &paymentspbv1.GetEventRequest{EventId: evt})
	require.Equal(t, "NOT_FOUND", explain(t, err).reason, "another account's key never sees these events")
}

func TestCatchUpNeverSkipsAnEventWhoseTransactionCommitsLate(t *testing.T) {
	a := newAPI(t, 100)
	pool := a.db.(*pgxpool.Pool)
	as := withKey(a.ctx, a.key(developerpbv1.Environment_ENVIRONMENT_TEST))
	event := func(tx pgx.Tx) {
		now, err := store.New(tx).Now(a.ctx)
		require.NoError(t, err)
		id := uuid.New()
		data := fmt.Sprintf(`{"id":%q,"type":"payment_intent.succeeded"}`, publicid.Encode(publicid.Event, id))
		_, err = store.New(tx).CreateEvent(a.ctx, store.CreateEventParams{ID: id, AccountID: a.account.ID, Environment: store.EnvironmentTest, Type: "payment_intent.succeeded", Data: []byte(data), CreatedAt: now})
		require.NoError(t, err)
	}
	begin := func() pgx.Tx {
		tx, err := pool.Begin(a.ctx)
		require.NoError(t, err)
		t.Cleanup(func() { _ = tx.Rollback(a.ctx) })
		_, err = tx.Exec(a.ctx, "SELECT pg_current_xact_id()")
		require.NoError(t, err)
		return tx
	}
	ids := func(after string) []string {
		page, err := a.server().events.ListEvents(as, &paymentspbv1.ListEventsRequest{AfterEventId: after})
		require.NoError(t, err)
		var out []string
		for _, e := range page.Events {
			out = append(out, e.Id)
		}
		return out
	}

	older, younger := begin(), begin()
	event(younger)
	event(older)
	require.NoError(t, older.Commit(a.ctx))
	seen := ids("")
	require.Len(t, seen, 1, "the open transaction's event is not shown yet")

	require.NoError(t, younger.Commit(a.ctx))
	require.Len(t, ids(seen[0]), 1, "the event written earlier but committed later still comes after the one the shop already has")

	last := ids(seen[0])[0]
	older, younger = begin(), begin()
	event(older)
	event(younger)
	require.NoError(t, younger.Commit(a.ctx))
	require.Empty(t, ids(last), "nothing from a younger transaction is shown while an older one could still add an event before it")
	require.NoError(t, older.Commit(a.ctx))
	require.Len(t, ids(last), 2)
}
