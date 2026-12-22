package server

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
	gatewaypbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/gateway/v1"
)

var notificationSecret = strings.Repeat("N", 32)

func (a *api) notifications() *gatewaypbv1.Notifications {
	a.t.Helper()
	g, err := a.gateways.GetGateway(a.asMerchant(), &gatewaypbv1.GetGatewayRequest{GatewayId: publicid.Encode(publicid.Gateway, a.gateway.ID)})
	require.NoError(a.t, err)
	return g.Notifications
}

func (a *api) saveNotificationSecret() {
	a.t.Helper()
	_, err := a.gateways.SetGatewayNotificationSecret(a.asMerchant(), &gatewaypbv1.SetGatewayNotificationSecretRequest{GatewayId: publicid.Encode(publicid.Gateway, a.gateway.ID), NotificationSecret: notificationSecret})
	require.NoError(a.t, err)
}

func (a *api) notify(gatewayID, secret, orderID string) int {
	a.t.Helper()
	req, err := http.NewRequestWithContext(a.ctx, http.MethodPost, a.url+"/v1/gateways/"+gatewayID+"/notifications", strings.NewReader(fmt.Sprintf(`{"order":{"id":%q,"status":"CAPTURED"},"result":"SUCCESS"}`, orderID)))
	require.NoError(a.t, err)
	req.Header.Set("Content-Type", "application/json;charset=utf-8")
	if secret != "" {
		req.Header.Set("X-Notification-Secret", secret)
	}
	res, err := http.DefaultClient.Do(req)
	require.NoError(a.t, err)
	require.NoError(a.t, res.Body.Close())
	return res.StatusCode
}

func (a *api) jobsOf(kind string) int {
	a.t.Helper()
	var n int
	require.NoError(a.t, a.db.QueryRow(a.ctx, "SELECT count(*) FROM river.river_job WHERE kind = $1", kind).Scan(&n))
	return n
}

func (a *api) othersAttempt(status store.PaymentAttemptStatus) store.PaymentAttempt {
	a.t.Helper()
	other, _ := a.seed.AccountWithOwner()
	g := a.seed.Gateway(other.ID, store.EnvironmentTest)
	return a.seed.SetAttemptStatus(a.seed.Attempt(a.seed.PaymentIntent(other.ID, store.EnvironmentTest), g.ID), status)
}

func (a *api) paid() store.PaymentAttempt {
	a.t.Helper()
	capturing := a.seed.Capturing(a.seed.SetAttemptStatus(a.seed.Attempt(a.seed.PaymentIntent(a.account.ID, store.EnvironmentTest), a.gateway.ID), store.PaymentAttemptStatusRequiresAction))
	return a.seed.SetAttemptStatus(capturing, store.PaymentAttemptStatusSucceeded)
}

func (a *api) gatewayID() string { return publicid.Encode(publicid.Gateway, a.gateway.ID) }

func TestANotificationSecretMovesTheGatewayFromNotSetUpToWaiting(t *testing.T) {
	a := newAPI(t, 100)
	require.Equal(t, gatewaypbv1.Notifications_STATE_NOT_SET_UP, a.notifications().State)

	_, err := a.gateways.SetGatewayNotificationSecret(a.asMerchant(), &gatewaypbv1.SetGatewayNotificationSecretRequest{GatewayId: a.gatewayID(), NotificationSecret: "too short"})
	require.Equal(t, "NOTIFICATION_SECRET_INVALID", explain(t, err).reason)

	member := a.as(a.signIn("member@example.com"))
	a.join("member@example.com", a.account.OrganizationID, "member")
	_, err = a.gateways.SetGatewayNotificationSecret(member, &gatewaypbv1.SetGatewayNotificationSecretRequest{GatewayId: a.gatewayID(), NotificationSecret: notificationSecret})
	require.Error(t, err, "members cannot change where payment updates come from")

	a.saveNotificationSecret()
	require.Equal(t, gatewaypbv1.Notifications_STATE_WAITING, a.notifications().State)

	_, err = a.gateways.ClearGatewayNotificationSecret(a.asMerchant(), &gatewaypbv1.ClearGatewayNotificationSecretRequest{GatewayId: a.gatewayID()})
	require.NoError(t, err)
	require.Equal(t, gatewaypbv1.Notifications_STATE_NOT_SET_UP, a.notifications().State)
}

func TestANotificationCheckedAgainstTheOldSecretMarksNothingAfterANewOne(t *testing.T) {
	a := newAPI(t, 100)
	a.saveNotificationSecret()
	checked, err := a.q.GetGateway(a.ctx, a.gateway.ID)
	require.NoError(t, err)

	a.saveNotificationSecret()
	now := time.Now()
	require.NoError(t, a.q.NoteGatewayNotificationReceived(a.ctx, store.NoteGatewayNotificationReceivedParams{ID: checked.ID, NotificationReceivedAt: &now, NotificationSecretSetAt: checked.NotificationSecretSetAt}))
	require.NoError(t, a.q.NoteGatewayNotificationRefused(a.ctx, store.NoteGatewayNotificationRefusedParams{ID: checked.ID, NotificationRefusedAt: &now, NotificationSecretSetAt: checked.NotificationSecretSetAt}))
	require.Equal(t, gatewaypbv1.Notifications_STATE_WAITING, a.notifications().State, "the new secret has proven nothing yet")
}

func TestOnlyACaptureThatBroughtNoUpdateMakesUpdatesMissing(t *testing.T) {
	a := newAPI(t, 100)
	a.saveNotificationSecret()
	_, err := a.db.Exec(a.ctx, "UPDATE gateways SET notification_secret_set_at = now() - interval '31 days', notification_received_at = now() - interval '30 days' WHERE id = $1", a.gateway.ID)
	require.NoError(t, err)
	require.Equal(t, gatewaypbv1.Notifications_STATE_RECEIVING, a.notifications().State, "a quiet month without sales is not a problem")

	paid := a.paid()
	require.Equal(t, gatewaypbv1.Notifications_STATE_RECEIVING, a.notifications().State, "a capture sent just now still has time to bring its update")
	refused := a.seed.SetAttemptStatus(a.seed.Capturing(a.seed.SetAttemptStatus(a.seed.Attempt(a.seed.PaymentIntent(a.account.ID, store.EnvironmentTest), a.gateway.ID), store.PaymentAttemptStatusRequiresAction)), store.PaymentAttemptStatusFailed)
	_, err = a.db.Exec(a.ctx, "UPDATE payment_attempts SET capture_sent_at = now() - interval '2 hours' WHERE id = $1", refused.ID)
	require.NoError(t, err)
	require.Equal(t, gatewaypbv1.Notifications_STATE_RECEIVING, a.notifications().State, "a capture MPGS refused made no transaction and brings no update")

	_, err = a.db.Exec(a.ctx, "UPDATE payment_attempts SET capture_sent_at = now() - interval '2 hours' WHERE id = $1", paid.ID)
	require.NoError(t, err)
	require.Equal(t, gatewaypbv1.Notifications_STATE_MISSING, a.notifications().State, "a capture two hours old with no update since is")

	require.Equal(t, http.StatusOK, a.notify(a.gatewayID(), notificationSecret, paid.ID.String()))
	require.Equal(t, gatewaypbv1.Notifications_STATE_RECEIVING, a.notifications().State)
}

func TestASecretSavedButNeverEnabledInThePortalDoesNotWaitForever(t *testing.T) {
	a := newAPI(t, 100)
	a.saveNotificationSecret()
	paid := a.paid()
	require.Equal(t, gatewaypbv1.Notifications_STATE_WAITING, a.notifications().State)
	_, err := a.db.Exec(a.ctx, "UPDATE payment_attempts SET capture_sent_at = now() - interval '2 hours' WHERE id = $1", paid.ID)
	require.NoError(t, err)
	require.Equal(t, gatewaypbv1.Notifications_STATE_WAITING, a.notifications().State, "that payment came before the secret was saved")

	_, err = a.db.Exec(a.ctx, "UPDATE gateways SET notification_secret_set_at = now() - interval '3 hours' WHERE id = $1", a.gateway.ID)
	require.NoError(t, err)
	require.Equal(t, gatewaypbv1.Notifications_STATE_MISSING, a.notifications().State, "a payment after the secret, with no update in an hour, means the portal is not sending")
}

func TestAWrongSecretIsRefusedAndShowsOnTheGateway(t *testing.T) {
	a := newAPI(t, 100)
	a.saveNotificationSecret()
	attempt := a.seed.Attempt(a.seed.PaymentIntent(a.account.ID, store.EnvironmentTest), a.gateway.ID)

	require.Equal(t, http.StatusUnauthorized, a.notify(a.gatewayID(), "", attempt.ID.String()))
	require.Equal(t, http.StatusUnauthorized, a.notify(a.gatewayID(), strings.Repeat("x", 32), attempt.ID.String()))
	require.Equal(t, gatewaypbv1.Notifications_STATE_REFUSED, a.notifications().State, "the merchant sees the secret does not match instead of waiting forever")

	require.Equal(t, http.StatusOK, a.notify(a.gatewayID(), notificationSecret, attempt.ID.String()))
	n := a.notifications()
	require.Equal(t, gatewaypbv1.Notifications_STATE_RECEIVING, n.State)
	require.NotNil(t, n.LastReceiveTime)

	a.saveNotificationSecret()
	require.Equal(t, gatewaypbv1.Notifications_STATE_WAITING, a.notifications().State, "a new secret waits for its own first notification")
	require.Equal(t, http.StatusOK, a.notify(a.gatewayID(), notificationSecret, attempt.ID.String()))
	require.Equal(t, gatewaypbv1.Notifications_STATE_RECEIVING, a.notifications().State, "even within a minute of the last one")
}

func TestAStrangerCannotMakeAWorkingGatewayLookRefused(t *testing.T) {
	a := newAPI(t, 100)
	a.saveNotificationSecret()
	attempt := a.seed.Attempt(a.seed.PaymentIntent(a.account.ID, store.EnvironmentTest), a.gateway.ID)
	require.Equal(t, http.StatusOK, a.notify(a.gatewayID(), notificationSecret, attempt.ID.String()))

	stranger := strings.Repeat("x", 32)
	require.Equal(t, http.StatusUnauthorized, a.notify(a.gatewayID(), stranger, "order-1"))
	require.Equal(t, http.StatusUnauthorized, a.notify(a.gatewayID(), stranger, "0b4a8a1e-6a65-4c34-9a3f-2f8b6b1c9d10"))
	theirs := a.othersAttempt(store.PaymentAttemptStatusCreated)
	require.Equal(t, http.StatusUnauthorized, a.notify(a.gatewayID(), stranger, theirs.ID.String()))
	require.Equal(t, gatewaypbv1.Notifications_STATE_RECEIVING, a.notifications().State)
}

func TestANotificationAsksForOneCheckOfItsAttempt(t *testing.T) {
	a := newAPI(t, 100)
	a.saveNotificationSecret()
	intent := a.seed.PaymentIntent(a.account.ID, store.EnvironmentTest)

	waiting := a.seed.SetAttemptStatus(a.seed.Attempt(intent, a.gateway.ID), store.PaymentAttemptStatusRequiresAction)
	for range 20 {
		require.Equal(t, http.StatusOK, a.notify(a.gatewayID(), notificationSecret, waiting.ID.String()))
	}
	require.Equal(t, 1, a.jobsOf("payments.attempts_check"), "twenty redeliveries ask for one check")

	captured := a.seed.SetAttemptStatus(a.seed.Capturing(a.seed.SetAttemptStatus(a.seed.Attempt(a.seed.PaymentIntent(a.account.ID, store.EnvironmentTest), a.gateway.ID), store.PaymentAttemptStatusRequiresAction)), store.PaymentAttemptStatusFailed)
	jobs := testutil.Jobs(t, a.deps.dbPool)
	_, err := jobs.Insert(a.ctx, payments.RecheckCaptureArgs{AttemptID: captured.ID}, &river.InsertOpts{ScheduledAt: time.Now().Add(time.Hour)})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, a.notify(a.gatewayID(), notificationSecret, captured.ID.String()))
	require.Equal(t, 2, a.jobsOf("payments.attempts_check"), "a failed capture with a recheck planned for later is still checked now")

	require.Equal(t, http.StatusOK, a.notify(a.gatewayID(), notificationSecret, "order-from-another-shop"))
	require.Equal(t, 2, a.jobsOf("payments.attempts_check"))
}

func TestAnotherGatewaysAttemptIsNeverChecked(t *testing.T) {
	a := newAPI(t, 100)
	a.saveNotificationSecret()
	theirs := a.othersAttempt(store.PaymentAttemptStatusRequiresAction)
	require.Equal(t, http.StatusOK, a.notify(a.gatewayID(), notificationSecret, theirs.ID.String()))
	require.Equal(t, 0, a.jobsOf("payments.attempts_check"))
	mine := a.seed.SetAttemptStatus(a.seed.Attempt(a.seed.PaymentIntent(a.account.ID, store.EnvironmentTest), a.gateway.ID), store.PaymentAttemptStatusRequiresAction)
	require.Equal(t, http.StatusOK, a.notify(a.gatewayID(), notificationSecret, mine.ID.String()))
	require.Equal(t, 1, a.jobsOf("payments.attempts_check"), "the same notification for this gateway's own attempt does ask")
}

func TestUnknownAndDeletedGateways(t *testing.T) {
	a := newAPI(t, 100)
	require.Equal(t, http.StatusNotFound, a.notify(publicid.Encode(publicid.Gateway, a.account.ID), notificationSecret, "x"))
	a.saveNotificationSecret()
	_, err := a.gateways.DeactivateGateway(a.asMerchant(), &gatewaypbv1.DeactivateGatewayRequest{GatewayId: a.gatewayID()})
	require.NoError(t, err)
	_, err = a.gateways.DeleteGateway(a.asMerchant(), &gatewaypbv1.DeleteGatewayRequest{GatewayId: a.gatewayID()})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, a.notify(a.gatewayID(), notificationSecret, "x"), "a deleted gateway answers OK so MPGS stops retrying")
}

func TestTheNotificationSecretNeverReachesTheLogs(t *testing.T) {
	a := newAPI(t, 100)
	a.saveNotificationSecret()
	var logs bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&logs)
	t.Cleanup(func() { log.Logger = previous })
	wrong := strings.Repeat("W", 32)
	a.notify(a.gatewayID(), wrong, "x")
	a.notify(a.gatewayID(), notificationSecret, "x")
	require.NotEmpty(t, logs.String())
	require.NotContains(t, logs.String(), wrong)
	require.NotContains(t, logs.String(), notificationSecret)
}
