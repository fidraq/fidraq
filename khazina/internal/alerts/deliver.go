package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

const (
	Queue           = "alerts"
	deliverAttempts = 10
	deliverTimeout  = 10 * time.Second
	quietFor        = time.Hour
)

type DeliverArgs struct {
	Alert   Kind              `json:"alert" river:"unique"`
	Subject string            `json:"subject" river:"unique"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
	Error   string            `json:"error,omitempty"`
	At      time.Time         `json:"at"`
}

func (DeliverArgs) Kind() string { return "alerts.deliver" }

func (DeliverArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: Queue, MaxAttempts: deliverAttempts, UniqueOpts: river.UniqueOpts{ByArgs: true, ByPeriod: quietFor}}
}

func subject(a Alert) string {
	for _, key := range []string{"attempt_id", "gateway_id", "intent_id", "session_id"} {
		if id := a.Fields[key]; id != "" {
			return id + " " + a.Message
		}
	}
	return a.Message
}

type queued struct {
	jobs *river.Client[pgx.Tx]
}

func NewSender(jobs *river.Client[pgx.Tx]) Sender {
	return queued{jobs: jobs}
}

func (q queued) Send(ctx context.Context, a Alert, at time.Time) error {
	args := DeliverArgs{Alert: a.Kind, Subject: subject(a), Message: a.Message, Fields: a.Fields, At: at.UTC()}
	if a.Err != nil {
		args.Error = a.Err.Error()
	}
	if _, err := q.jobs.Insert(ctx, args, nil); err != nil {
		return fmt.Errorf("queue the alert: %w", err)
	}
	return nil
}

type DeliverWorker struct {
	river.WorkerDefaults[DeliverArgs]
	url    string
	client *http.Client
}

func NewDeliverWorker(url string, client *http.Client) *DeliverWorker {
	return &DeliverWorker{url: url, client: client}
}

func (w *DeliverWorker) Timeout(*river.Job[DeliverArgs]) time.Duration { return deliverTimeout }

func (w *DeliverWorker) Work(ctx context.Context, job *river.Job[DeliverArgs]) error {
	body := make(map[string]string, len(job.Args.Fields)+4)
	for k, v := range job.Args.Fields {
		body[k] = v
	}
	body["alert"] = string(job.Args.Alert)
	body["message"] = job.Args.Message
	body["at"] = job.Args.At.Format(time.RFC3339)
	delete(body, "error")
	if job.Args.Error != "" {
		body["error"] = job.Args.Error
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode the alert: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build the alert request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := w.client.Do(req)
	if err != nil {
		return fmt.Errorf("send the alert: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	_ = res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("the alert webhook answered %d", res.StatusCode)
	}
	return nil
}
