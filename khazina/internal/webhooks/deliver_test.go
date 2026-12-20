package webhooks

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/pkg/webhooksign"
)

func TestRetriesSpreadOverAboutThreeDays(t *testing.T) {
	at := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	start := at
	for attempt := 1; ; attempt++ {
		next, ok := NextAttempt(attempt, at)
		if !ok {
			require.Equal(t, MaxAttempts(), attempt)
			break
		}
		require.True(t, next.After(at))
		at = next
	}
	total := at.Sub(start)
	require.Greater(t, total, DisableAfter, "the last try comes after the three-day turn-off, so one failing event is enough to reach it")
	require.Equal(t, 8, MaxAttempts())
}

func TestASentMessageVerifiesWithTheStandardHeaders(t *testing.T) {
	secret, err := webhooksign.NewSecret()
	require.NoError(t, err)
	var got webhooksign.Headers
	var body []byte
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = webhooksign.Headers{ID: r.Header.Get("webhook-id"), Timestamp: r.Header.Get("webhook-timestamp"), Signature: r.Header.Get("webhook-signature")}
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	s := &Sender{client: srv.Client()}
	res := s.Send(context.Background(), Target{URL: srv.URL, Secret: secret}, Message{ID: "evt_1", Body: []byte(`{"a":1}`)}, time.Now())
	require.NoError(t, res.Err)
	require.True(t, res.Succeeded())
	require.Equal(t, "evt_1", got.ID)
	require.NoError(t, webhooksign.Verify(secret, got, body, time.Now()))
}

func TestOnlyA2xxCounts(t *testing.T) {
	for code, ok := range map[int]bool{200: true, 299: true, 301: false, 400: false, 500: false} {
		require.Equal(t, ok, Result{StatusCode: code}.Succeeded(), code)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	s := &Sender{client: srv.Client()}
	res := s.Send(context.Background(), Target{URL: srv.URL, Secret: "whsec_dGVzdA=="}, Message{ID: "evt_1"}, time.Now())
	require.ErrorIs(t, res.Err, ErrNotHTTPS)
}
