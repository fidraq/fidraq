package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type hook struct {
	mu     sync.Mutex
	bodies []map[string]string
	fail   int
}

func (h *hook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fail > 0 {
		h.fail--
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var body map[string]string
	if err := json.Unmarshal(raw, &body); err != nil || r.Header.Get("Content-Type") != "application/json" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	h.bodies = append(h.bodies, body)
}

func testAlerter(t *testing.T, h *hook, now *time.Time) *alerter {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	a := newAlerter(srv.URL, "fidraq-db")
	a.client = srv.Client()
	a.now = func() time.Time { return *now }
	a.wait = func(context.Context, int) error { return nil }
	return a
}

func TestAlertsLookLikeKhazinas(t *testing.T) {
	h := &hook{}
	now := time.Date(2026, 12, 22, 3, 0, 5, 0, time.UTC)
	a := testAlerter(t, h, &now)
	a.raise(context.Background(), backupFailed, "the full backup of fidraq-db failed; the earlier ones are kept", errors.New("barman-cloud-backup: exit status 1: no such bucket"))
	a.flushWithin(time.Minute)
	require.Equal(t, []map[string]string{{
		"alert":   "backup_failed",
		"message": "the full backup of fidraq-db failed; the earlier ones are kept",
		"at":      "2026-12-22T03:00:05Z",
		"db_name": "fidraq-db",
		"error":   "barman-cloud-backup: exit status 1: no such bucket",
	}}, h.bodies)
}

func TestTheSameAlertIsSentOnceAnHour(t *testing.T) {
	h := &hook{}
	now := time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)
	a := testAlerter(t, h, &now)
	ctx := context.Background()
	a.raise(ctx, logBackupFailing, "x", nil)
	now = now.Add(59 * time.Minute)
	a.raise(ctx, logBackupFailing, "x", nil)
	a.raise(ctx, backupMissing, "y", nil)
	now = now.Add(time.Minute)
	a.raise(ctx, logBackupFailing, "x", nil)
	a.flushWithin(time.Minute)
	kinds := map[string]int{}
	for _, b := range h.bodies {
		kinds[b["alert"]]++
	}
	require.Equal(t, map[string]int{"log_backup_failing": 2, "backup_missing": 1}, kinds)
}

func TestAnAlertIsTriedAgainUntilTheWebhookTakesIt(t *testing.T) {
	h := &hook{fail: 3}
	now := time.Now()
	a := testAlerter(t, h, &now)
	a.raise(context.Background(), localCopyFailed, "z", nil)
	a.flushWithin(time.Minute)
	require.Len(t, h.bodies, 1)

	h = &hook{fail: alertAttempts}
	a = testAlerter(t, h, &now)
	a.raise(context.Background(), localCopyFailed, "z", nil)
	a.flushWithin(time.Minute)
	require.Empty(t, h.bodies, "it gives up after a fixed number of tries")
}

func TestARepeatedAlertIsLoggedOnceAnHourToo(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	now := time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)
	a := newAlerter("", "fidraq-db")
	a.now = func() time.Time { return now }
	for range 30 {
		a.raise(context.Background(), logBackupFailing, "x", nil)
		now = now.Add(time.Minute)
	}
	now = now.Add(30 * time.Minute)
	a.raise(context.Background(), logBackupFailing, "x", nil)
	require.Equal(t, 2, strings.Count(logs.String(), "alert=log_backup_failing"), "log tools that page on the alert field page once an hour, not every minute")
}

func TestStoppingWaitsOnlyBrieflyForAlerts(t *testing.T) {
	blocked := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-blocked }))
	t.Cleanup(func() { close(blocked); srv.Close() })
	a := newAlerter(srv.URL, "fidraq-db")
	a.raise(context.Background(), backupFailed, "x", nil)
	started := time.Now()
	a.flushWithin(100 * time.Millisecond)
	require.Less(t, time.Since(started), 2*time.Second)
}
