package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

type alertKind string

const (
	backupFailed     alertKind = "backup_failed"
	backupMissing    alertKind = "backup_missing"
	logBackupFailing alertKind = "log_backup_failing"
	localCopyFailed  alertKind = "local_copy_failed"
)

const (
	alertQuietFor = time.Hour
	alertAttempts = 10
	alertTimeout  = 10 * time.Second

	alertFlushLimit = 8 * time.Second
)

type alerter struct {
	url    string
	dbName string
	client *http.Client
	now    func() time.Time
	wait   func(ctx context.Context, attempt int) error

	mu   sync.Mutex
	last map[alertKind]time.Time
	sent sync.WaitGroup
}

func newAlerter(url, dbName string) *alerter {
	return &alerter{
		url:    url,
		dbName: dbName,
		client: &http.Client{Timeout: alertTimeout},
		now:    time.Now,
		wait:   backoff,
		last:   map[alertKind]time.Time{},
	}
}

func backoff(ctx context.Context, attempt int) error {
	delay := time.Duration(1<<min(attempt, 8)) * time.Second
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
		return nil
	}
}

func (a *alerter) raise(ctx context.Context, kind alertKind, message string, cause error) {
	at := a.now().UTC()
	a.mu.Lock()
	if last, ok := a.last[kind]; ok && at.Sub(last) < alertQuietFor {
		a.mu.Unlock()
		return
	}
	a.last[kind] = at
	a.mu.Unlock()
	attrs := []any{"alert", string(kind), "db_name", a.dbName}
	if cause != nil {
		attrs = append(attrs, "error", cause.Error())
	}
	slog.Error(message, attrs...)
	if a.url == "" {
		return
	}
	body := map[string]string{"alert": string(kind), "message": message, "at": at.Format(time.RFC3339), "db_name": a.dbName}
	if cause != nil {
		body["error"] = cause.Error()
	}
	a.sent.Add(1)
	go func() {
		defer a.sent.Done()
		a.deliver(context.WithoutCancel(ctx), body)
	}()
}

func (a *alerter) deliver(ctx context.Context, body map[string]string) {
	payload, err := json.Marshal(body)
	if err != nil {
		slog.Error("could not encode the alert", "error", err)
		return
	}
	for attempt := 1; ; attempt++ {
		err := a.post(ctx, payload)
		if err == nil {
			return
		}
		if attempt == alertAttempts {
			slog.Error("could not deliver the alert to ALERT_WEBHOOK_URL; it is only in this log", "alert", body["alert"], "error", err)
			return
		}
		if a.wait(ctx, attempt) != nil {
			return
		}
	}
}

func (a *alerter) post(ctx context.Context, payload []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("the webhook answered %d", res.StatusCode)
	}
	return nil
}

func (a *alerter) flushWithin(limit time.Duration) {
	done := make(chan struct{})
	go func() {
		a.sent.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(limit):
		slog.Error("stopping before every alert reached ALERT_WEBHOOK_URL; the ones left are only in this log")
	}
}
