package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/clients/email"
	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
	"github.com/fidraq/fidraq/khazina/internal/testutil/seed"
	"github.com/fidraq/fidraq/khazina/internal/transport/paymentsapi"
)

func TestTheRunnerWorksPaymentJobsScheduledJobsAndDeliversAlerts(t *testing.T) {
	ctx := context.Background()
	db := testutil.SetupIsolatedDB(t)
	q := store.New(db.Pool)
	s := seed.New(t, db.Pool)
	account := s.Account()
	intent := s.PaymentIntent(account.ID, store.EnvironmentTest)
	session := s.Session(intent)
	_, err := db.Pool.Exec(ctx, "UPDATE checkout_sessions SET expires_at = now() - interval '1 minute' WHERE id = $1", session.ID)
	require.NoError(t, err)

	received := make(chan map[string]any, 1)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var got map[string]any
		if json.Unmarshal(body, &got) == nil {
			received <- got
		}
	}))
	t.Cleanup(hook.Close)

	inserter, err := newInserter(db.Pool)
	require.NoError(t, err)
	sender := alerts.NewSender(inserter)
	adapters, err := payments.NewAdapters(payments.AdaptersConfig{EncryptionKey: bytes.Repeat([]byte{1}, 32), RequestLog: payments.NewRequestLog(q)})
	require.NoError(t, err)
	pay, err := payments.New(db.Pool, identity.NewAccounts(db.Pool), inserter, adapters, payments.Config{CheckoutURL: "https://checkout.fidraq.test", ClientSecretKey: bytes.Repeat([]byte{7}, 32), Events: paymentsapi.EventRenderer{}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pay.Close()) })
	runner, err := newRunner(db.Pool, pay, identity.New(db.Pool, &mailbox{}, email.NewTemplates()), runnerConfig{alertWebhook: hook.URL, dashboardOrigin: "https://dashboard.fidraq.test", webhookSecrets: adapters.WebhookSecrets()}, sender)
	require.NoError(t, err)
	completed, cancel := runner.Subscribe(river.EventKindJobCompleted, river.EventKindJobFailed)
	t.Cleanup(cancel)
	require.NoError(t, runner.Start(ctx))
	t.Cleanup(func() { require.NoError(t, runner.Stop(context.Background())) })

	waitForKind(t, completed, payments.ExpireSessionArgs{}.Kind())
	var status store.CheckoutSessionStatus
	require.NoError(t, db.Pool.QueryRow(ctx, "SELECT status FROM checkout_sessions WHERE id = $1", session.ID).Scan(&status))
	require.Equal(t, store.CheckoutSessionStatusExpired, status)

	later := s.Session(s.PaymentIntent(account.ID, store.EnvironmentTest))
	_, err = db.Pool.Exec(ctx, "UPDATE checkout_sessions SET expires_at = now() - interval '1 minute' WHERE id = $1", later.ID)
	require.NoError(t, err)
	tx, err := db.Pool.Begin(ctx)
	require.NoError(t, err)
	opts := payments.ExpireSessionArgs{}.InsertOpts()
	opts.ScheduledAt = time.Now().Add(2 * time.Second)
	_, err = inserter.InsertTx(ctx, tx, payments.ExpireSessionArgs{SessionID: later.ID}, &opts)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))
	waitForKind(t, completed, payments.ExpireSessionArgs{}.Kind())
	require.NoError(t, db.Pool.QueryRow(ctx, "SELECT status FROM checkout_sessions WHERE id = $1", later.ID).Scan(&status))
	require.Equal(t, store.CheckoutSessionStatusExpired, status, "a job scheduled in a transaction by the insert-only client runs on time")

	alerts.Raise(alerts.WithSender(ctx, sender), alerts.Alert{Kind: alerts.CaptureUnresolved, Message: "check it", Fields: map[string]string{"attempt_id": "att_x"}})
	select {
	case got := <-received:
		require.Equal(t, "capture_unresolved", got["alert"])
		require.Equal(t, "att_x", got["attempt_id"])
	case <-time.After(15 * time.Second):
		t.Fatal("the alert never reached the webhook")
	}
}

func waitForKind(t *testing.T, events <-chan *river.Event, kind string) {
	t.Helper()
	deadline := time.After(15 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Job.Kind != kind {
				continue
			}
			require.Equal(t, river.EventKindJobCompleted, e.Kind, "the %s job failed: %v", kind, e.Job.Errors)
			return
		case <-deadline:
			t.Fatalf("no %s job finished", kind)
		}
	}
}

func TestEveryJobGetsALoggerAndTheAlertSender(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&logs)
	t.Cleanup(func() { log.Logger = previous })
	sender := &recordingSender{}
	m := &jobContext{sender: sender}

	err := m.Work(context.Background(), &rivertype.JobRow{ID: 42, Kind: "payments.attempts_watch_capture", Attempt: 2}, func(ctx context.Context) error {
		alerts.Raise(ctx, alerts.Alert{Kind: alerts.CaptureUnresolved, Message: "still capturing"})
		return nil
	})

	require.NoError(t, err)
	require.Contains(t, logs.String(), `"job_kind":"payments.attempts_watch_capture"`)
	require.Contains(t, logs.String(), `"job_id":42`)
	require.Contains(t, logs.String(), `"alert":"capture_unresolved"`)
	require.Len(t, sender.sent, 1)
}

type recordingSender struct{ sent []alerts.Alert }

func (r *recordingSender) Send(_ context.Context, a alerts.Alert, _ time.Time) error {
	r.sent = append(r.sent, a)
	return nil
}
