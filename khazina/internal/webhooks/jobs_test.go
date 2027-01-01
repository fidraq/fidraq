package webhooks

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/database"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/webhooksign"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
	"github.com/fidraq/fidraq/khazina/internal/testutil/seed"
)

type plainSecrets struct{}

func (plainSecrets) Open(_ uuid.UUID, sealed []byte) (string, error) { return string(sealed), nil }

type bench struct {
	t        *testing.T
	ctx      context.Context
	db       *pgxpool.Pool
	q        *store.Queries
	worker   *deliver
	endpoint store.WebhookEndpoint
	event    store.Event
	answer   atomic.Int32
	body     atomic.Value
}

func newBench(t *testing.T) *bench {
	db := testutil.SetupIsolatedDB(t)
	ctx := context.Background()
	account := seed.New(t, db.Pool).Account()
	q := store.New(db.Pool)
	b := &bench{t: t, ctx: ctx, db: db.Pool, q: q}
	b.answer.Store(http.StatusOK)
	b.body.Store([]byte{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(int(b.answer.Load()))
		_, _ = w.Write(b.body.Load().([]byte))
	}))
	t.Cleanup(srv.Close)

	now, err := q.Now(ctx)
	require.NoError(t, err)
	secret, err := webhooksign.NewSecret()
	require.NoError(t, err)
	b.endpoint, err = q.CreateWebhookEndpoint(ctx, store.CreateWebhookEndpointParams{
		ID: uuid.New(), AccountID: account.ID, Environment: store.EnvironmentTest,
		URL: srv.URL, EventTypes: []string{"payment_intent.succeeded"}, Secret: []byte(secret), CreatedAt: now,
	})
	require.NoError(t, err)
	b.event, err = q.CreateEvent(ctx, store.CreateEventParams{ID: uuid.New(), AccountID: account.ID, Environment: store.EnvironmentTest, Type: "payment_intent.succeeded", Data: []byte(`{"id":"pi_1"}`), CreatedAt: now})
	require.NoError(t, err)
	b.worker = &deliver{db: db.Pool, jobs: testutil.Jobs(t, db.Pool), sender: &Sender{client: srv.Client()}, secrets: plainSecrets{}}
	return b
}

func (b *bench) delivery() uuid.UUID {
	ids, err := b.q.ListEndpointsForEvent(b.ctx, store.ListEndpointsForEventParams{AccountID: b.endpoint.AccountID, Environment: b.endpoint.Environment, Type: b.event.Type})
	require.NoError(b.t, err)
	require.Equal(b.t, []uuid.UUID{b.endpoint.ID}, ids)
	id, err := b.q.CreateWebhookDelivery(b.ctx, store.CreateWebhookDeliveryParams{EventID: b.event.ID, EndpointID: b.endpoint.ID, AccountID: b.endpoint.AccountID, Environment: b.endpoint.Environment, CreatedAt: b.event.CreatedAt})
	require.NoError(b.t, err)
	return id
}

func (b *bench) work(args DeliverArgs) store.WebhookDelivery {
	require.NoError(b.t, b.worker.Work(b.ctx, &river.Job[DeliverArgs]{JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: jobRetries}, Args: args}))
	row, err := b.q.GetDeliveryForSend(b.ctx, args.DeliveryID)
	require.NoError(b.t, err)
	return row.WebhookDelivery
}

func (b *bench) run(id uuid.UUID, attempt int) store.WebhookDelivery {
	return b.work(DeliverArgs{DeliveryID: id, Attempt: attempt})
}

func (b *bench) endpointNow() store.WebhookEndpoint {
	e, err := b.q.GetWebhookEndpoint(b.ctx, b.endpoint.ID)
	require.NoError(b.t, err)
	return e
}

func (b *bench) failingFor(d time.Duration) {
	now, err := b.q.Now(b.ctx)
	require.NoError(b.t, err)
	since := now.Add(-d)
	require.NoError(b.t, b.q.SetEndpointFailing(b.ctx, store.SetEndpointFailingParams{ID: b.endpoint.ID, FailingSince: &since}))
}

func (b *bench) jobs(kind string) int {
	var n int
	require.NoError(b.t, b.db.QueryRow(b.ctx, "SELECT count(*) FROM "+database.RiverSchema+".river_job WHERE kind = $1", kind).Scan(&n))
	return n
}

func TestAnAnsweredDeliverySucceeds(t *testing.T) {
	b := newBench(t)
	d := b.run(b.delivery(), 1)
	require.Equal(t, store.WebhookDeliveryStatusSucceeded, d.Status)
	require.EqualValues(t, 1, d.Attempts)
	require.EqualValues(t, http.StatusOK, *d.ResponseStatus)
	require.Nil(t, d.NextAttemptAt)
}

func TestAFailedDeliveryIsRetriedLaterAndASuccessClearsTheFailure(t *testing.T) {
	b := newBench(t)
	b.answer.Store(http.StatusInternalServerError)
	id := b.delivery()
	d := b.run(id, 1)
	require.Equal(t, store.WebhookDeliveryStatusPending, d.Status)
	require.WithinDuration(t, d.LastAttemptAt.Add(time.Minute), *d.NextAttemptAt, time.Millisecond)
	require.NotNil(t, b.endpointNow().FailingSince)
	require.Equal(t, 1, b.jobs(DeliverArgs{}.Kind()))

	b.answer.Store(http.StatusOK)
	d = b.run(id, 2)
	require.Equal(t, store.WebhookDeliveryStatusSucceeded, d.Status)
	require.EqualValues(t, 2, d.Attempts)
	require.Nil(t, b.endpointNow().FailingSince)
}

func TestThreeDaysOfFailuresTurnTheEndpointOffEndTheRestAndEmailOnce(t *testing.T) {
	b := newBench(t)
	b.answer.Store(http.StatusServiceUnavailable)
	id := b.delivery()
	other, err := b.q.CreateEvent(b.ctx, store.CreateEventParams{ID: uuid.New(), AccountID: b.endpoint.AccountID, Environment: b.endpoint.Environment, Type: b.event.Type, Data: []byte(`{}`), CreatedAt: b.event.CreatedAt})
	require.NoError(t, err)
	waiting, err := b.q.CreateWebhookDelivery(b.ctx, store.CreateWebhookDeliveryParams{EventID: other.ID, EndpointID: b.endpoint.ID, AccountID: b.endpoint.AccountID, Environment: b.endpoint.Environment, CreatedAt: other.CreatedAt})
	require.NoError(t, err)

	b.failingFor(71 * time.Hour)
	b.run(id, 7)
	require.True(t, b.endpointNow().Enabled, "under three days the endpoint stays on")

	b.failingFor(72 * time.Hour)
	d := b.run(id, 8)
	e := b.endpointNow()
	require.False(t, e.Enabled)
	require.NotNil(t, e.DisabledAt)
	require.Equal(t, store.WebhookDeliveryStatusFailed, d.Status)
	require.Nil(t, d.NextAttemptAt)
	row, err := b.q.GetDeliveryForSend(b.ctx, waiting)
	require.NoError(t, err)
	require.Equal(t, store.WebhookDeliveryStatusFailed, row.WebhookDelivery.Status, "deliveries still waiting end with the endpoint, so none is stranded")
	require.Equal(t, 1, b.jobs(NoticeArgs{}.Kind()), "the email is a job queued with the change, so a crash cannot lose it")

	b.run(id, 8)
	require.Equal(t, 1, b.jobs(NoticeArgs{}.Kind()))
}

func TestAnEndpointTurnedOffSendsNothing(t *testing.T) {
	b := newBench(t)
	id := b.delivery()
	now, err := b.q.Now(b.ctx)
	require.NoError(t, err)
	require.NoError(t, b.q.DisableEndpoint(b.ctx, store.DisableEndpointParams{ID: b.endpoint.ID, DisabledAt: &now}))
	d := b.run(id, 1)
	require.EqualValues(t, 0, d.Attempts)
	require.Equal(t, store.WebhookDeliveryStatusFailed, d.Status, "a delivery queued just before its endpoint went off ends instead of waiting forever")
}

type brokenSecrets struct{}

func (brokenSecrets) Open(uuid.UUID, []byte) (string, error) {
	return "", errors.New("the key is gone")
}

func TestADeliveryTheJobCannotSendEndsWhenItsRetriesRunOut(t *testing.T) {
	b := newBench(t)
	id := b.delivery()
	b.worker.secrets = brokenSecrets{}
	job := func(attempt int) error {
		return b.worker.Work(b.ctx, &river.Job[DeliverArgs]{JobRow: &rivertype.JobRow{Attempt: attempt, MaxAttempts: jobRetries}, Args: DeliverArgs{DeliveryID: id, Attempt: 1}})
	}
	require.Error(t, job(1))
	row, err := b.q.GetDeliveryForSend(b.ctx, id)
	require.NoError(t, err)
	require.Equal(t, store.WebhookDeliveryStatusPending, row.WebhookDelivery.Status, "River tries again")
	require.Error(t, job(jobRetries))
	row, err = b.q.GetDeliveryForSend(b.ctx, id)
	require.NoError(t, err)
	require.Equal(t, store.WebhookDeliveryStatusFailed, row.WebhookDelivery.Status, "after River's last try the delivery ends, so it can be resent")
}

func TestAJobFromBeforeAResendNeitherSendsNorRecords(t *testing.T) {
	b := newBench(t)
	b.answer.Store(http.StatusInternalServerError)
	id := b.delivery()
	b.run(id, 1)
	require.NoError(t, b.q.RestartDelivery(b.ctx, store.RestartDeliveryParams{ID: id, Generation: 1}))

	stale := b.work(DeliverArgs{DeliveryID: id, Generation: 0, Attempt: 2})
	require.EqualValues(t, 1, stale.Attempts, "the old retry chain stops")

	b.answer.Store(http.StatusOK)
	fresh := b.work(DeliverArgs{DeliveryID: id, Generation: 1, Attempt: 1})
	require.Equal(t, store.WebhookDeliveryStatusSucceeded, fresh.Status)
	require.EqualValues(t, 2, fresh.Attempts)
}

func TestAnyAnswerBodyIsStoredAsReadableText(t *testing.T) {
	b := newBench(t)
	body := append([]byte(strings.Repeat("a", 1023)), "ب"...)
	body = append(body, 0x00, 0xff)
	b.body.Store(body)
	b.answer.Store(http.StatusBadRequest)
	d := b.run(b.delivery(), 1)
	require.Equal(t, strings.Repeat("a", 1023), *d.ResponseBody, "cut on a character boundary")
	require.True(t, utf8.ValidString(*d.ResponseBody))
	require.Equal(t, "xy", printable([]byte{'x', 0, 0xff, 'y'}))
}

func TestFailuresAreStoredAsCodesNeverRawErrors(t *testing.T) {
	b := newBench(t)
	require.NoError(t, b.q.SetEndpointFailing(b.ctx, store.SetEndpointFailingParams{ID: b.endpoint.ID, FailingSince: nil}))
	_, err := b.db.Exec(b.ctx, "UPDATE webhook_endpoints SET url = 'https://127.0.0.1:1/x' WHERE id = $1", b.endpoint.ID)
	require.NoError(t, err)
	b.worker.sender = NewSender()
	d := b.run(b.delivery(), 1)
	require.Equal(t, "not_public", *d.Error, "no address or Go error text reaches the merchant")
}

func TestADeliveryIsStampedWhenItHeldItsLocks(t *testing.T) {
	b := newBench(t)
	id := b.delivery()
	b.worker.db = testutil.HoldingPool(t, b.db)

	ctx, held := testutil.HoldAfterBegin(t, b.ctx, b.db)
	done := make(chan error, 1)
	go func() {
		done <- b.worker.Work(ctx, &river.Job[DeliverArgs]{JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: jobRetries}, Args: DeliverArgs{DeliveryID: id, Attempt: 1}})
	}()
	waited := held.Begun()
	held.Release()
	require.NoError(t, <-done)

	row, err := b.q.GetDeliveryForSend(b.ctx, id)
	require.NoError(t, err)
	require.Equal(t, store.WebhookDeliveryStatusSucceeded, row.WebhookDelivery.Status)
	require.True(t, row.WebhookDelivery.LastAttemptAt.After(waited), "the attempt is stamped after the wait, not when its transaction began")
}
