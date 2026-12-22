package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/testutil"
)

type recorder struct {
	sent []Alert
	fail error
}

func (r *recorder) Send(ctx context.Context, a Alert, _ time.Time) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.sent = append(r.sent, a)
	return r.fail
}

func TestRaiseLogsAndQueuesWithTheCallersFields(t *testing.T) {
	var logs bytes.Buffer
	r := &recorder{}
	ctx := WithSender(zerolog.New(&logs).WithContext(context.Background()), r)
	ctx = WithFields(ctx, map[string]string{"attempt_id": "att_1", "status": "capturing"})
	ctx, cancel := context.WithCancel(ctx)
	cancel()

	Raise(ctx, Alert{Kind: GatewayUnexpected, Message: "odd answer", Fields: map[string]string{"status": "processing"}, Err: errors.New("boom")})

	require.Len(t, r.sent, 1, "a caller that went away still gets its alert queued")
	require.Equal(t, map[string]string{"attempt_id": "att_1", "status": "processing"}, r.sent[0].Fields)
	require.Contains(t, logs.String(), `"alert":"gateway_unexpected"`)
	require.Contains(t, logs.String(), `"attempt_id":"att_1"`)
	require.Contains(t, logs.String(), `"error":"boom"`)
}

func TestRaiseWithoutASenderOnlyLogs(t *testing.T) {
	var logs bytes.Buffer
	Raise(zerolog.New(&logs).WithContext(context.Background()), Alert{Kind: InternalError, Message: "x"})
	require.Contains(t, logs.String(), `"alert":"internal_error"`)
}

func TestAnAlertThatCannotBeQueuedIsLogged(t *testing.T) {
	var logs bytes.Buffer
	ctx := WithSender(zerolog.New(&logs).WithContext(context.Background()), &recorder{fail: errors.New("db down")})
	Raise(ctx, Alert{Kind: CaptureUnresolved, Message: "x"})
	require.Contains(t, logs.String(), "only in this log")
	require.Equal(t, 1, strings.Count(logs.String(), `"alert":`), "log tools that page on the alert field page once")
	require.Contains(t, logs.String(), `"undelivered_alert":"capture_unresolved"`)
}

func TestTheSameAlertIsDeliveredOnceAnHour(t *testing.T) {
	db := testutil.SetupIsolatedDB(t)
	sender := NewSender(testutil.Jobs(t, db.Pool))
	ctx := zerolog.Nop().WithContext(context.Background())
	stuck := Alert{Kind: GatewayUnexpected, Message: "odd answer", Fields: map[string]string{"attempt_id": "att_1", "support_code": "a"}}
	again := Alert{Kind: GatewayUnexpected, Message: "odd answer", Fields: map[string]string{"attempt_id": "att_1", "support_code": "b"}}
	other := Alert{Kind: GatewayUnexpected, Message: "odd answer", Fields: map[string]string{"attempt_id": "att_2"}}
	otherKind := Alert{Kind: CaptureUnresolved, Message: "still capturing", Fields: map[string]string{"attempt_id": "att_1"}}

	for _, a := range []Alert{stuck, again, stuck, other, otherKind} {
		require.NoError(t, sender.Send(ctx, a, time.Now()))
	}

	var count int
	require.NoError(t, db.Pool.QueryRow(ctx, "SELECT count(*) FROM river.river_job WHERE kind = 'alerts.deliver'").Scan(&count))
	require.Equal(t, 3, count)
}

func TestDeliverPostsTheAlertAndFailsOnABadAnswer(t *testing.T) {
	var got map[string]string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = nil
		require.NoError(t, json.Unmarshal(body, &got))
		require.Equal(t, "application/json", r.Header.Get("Content-Type"))
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	w := NewDeliverWorker(srv.URL, srv.Client())
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	job := &river.Job[DeliverArgs]{Args: DeliverArgs{Alert: CaptureUnresolved, Message: "still capturing", Fields: map[string]string{"attempt_id": "att_1"}, Error: "x", At: at}}

	require.NoError(t, w.Work(context.Background(), job))
	require.Equal(t, map[string]string{"alert": "capture_unresolved", "message": "still capturing", "attempt_id": "att_1", "error": "x", "at": "2026-12-06T12:00:00Z"}, got)

	status = http.StatusBadGateway
	require.ErrorContains(t, w.Work(context.Background(), job), "502")

	status = http.StatusOK
	job.Args.Fields = map[string]string{"alert": "fake", "message": "fake", "at": "fake", "error": "fake", "gateway_id": "gw_1"}
	job.Args.Error = ""
	require.NoError(t, w.Work(context.Background(), job))
	require.Equal(t, map[string]string{"alert": "capture_unresolved", "message": "still capturing", "at": "2026-12-06T12:00:00Z", "gateway_id": "gw_1"}, got, "a field never overwrites the alert's own keys")
}
