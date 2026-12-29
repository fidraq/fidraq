package payments

import (
	"context"
	"fmt"
	"hash/fnv"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publichttp"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/pkg/webhooksign"
	"github.com/fidraq/fidraq/khazina/internal/webhooks"
)

const (
	MaxWebhookEndpoints   = 16
	maxWebhookURL         = 2048
	maxWebhookDescription = 500
)

type WebhookEndpoint struct {
	ID           uuid.UUID
	AccountID    uuid.UUID
	Environment  store.Environment
	URL          string
	Description  string
	EventTypes   []string
	Enabled      bool
	DisabledAt   *time.Time
	FailingSince *time.Time
	TurnOffAt    *time.Time
	Secret       string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type WebhookDelivery struct {
	ID             uuid.UUID
	EventID        uuid.UUID
	EventType      string
	Status         store.WebhookDeliveryStatus
	Attempts       int16
	ResponseStatus *int16
	ResponseBody   string
	Error          string
	LastAttemptAt  *time.Time
	NextAttemptAt  *time.Time
	CreatedAt      time.Time
}

type WebhookEndpointFields struct {
	URL         string
	Description string
	EventTypes  []string
	Enabled     bool
}

type CreateWebhookEndpointRequest struct {
	AccountID   uuid.UUID
	Environment store.Environment
	Fields      WebhookEndpointFields
}

type UpdateWebhookEndpointRequest struct {
	ID     uuid.UUID
	Fields WebhookEndpointFields
	Mask   []string
}

type ListWebhookDeliveriesRequest struct {
	EndpointID uuid.UUID
	Page       Page
}

type WebhookEndpoints struct {
	c       *core
	secrets WebhookSecrets
}

func (w *WebhookEndpoints) Create(ctx context.Context, r CreateWebhookEndpointRequest) (*WebhookEndpoint, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := validEnvironment(r.Environment); err != nil {
		return nil, err
	}
	fields, err := r.Fields.clean()
	if err != nil {
		return nil, err
	}
	if err := w.c.requireAccount(ctx, merchant, r.AccountID, r.Environment, identity.ManageWebhooks); err != nil {
		return nil, err
	}
	secret, err := webhooksign.NewSecret()
	if err != nil {
		return nil, err
	}
	id := uuid.New()
	sealed, err := w.secrets.Seal(id, secret)
	if err != nil {
		return nil, fmt.Errorf("seal the webhook secret: %w", err)
	}
	var row store.WebhookEndpoint
	err = w.c.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockAccountWebhooks(ctx, lockKey(r.AccountID)); err != nil {
			return fmt.Errorf("lock the account's endpoints: %w", err)
		}
		now, err := q.NowAfterLocking(ctx)
		if err != nil {
			return fmt.Errorf("read database time: %w", err)
		}
		count, err := q.CountWebhookEndpoints(ctx, store.CountWebhookEndpointsParams{AccountID: r.AccountID, Environment: r.Environment})
		if err != nil {
			return fmt.Errorf("count endpoints: %w", err)
		}
		if count >= MaxWebhookEndpoints {
			return conflict(reason.WebhookEndpointsExhausted)
		}
		row, err = q.CreateWebhookEndpoint(ctx, store.CreateWebhookEndpointParams{
			ID: id, AccountID: r.AccountID, Environment: r.Environment,
			URL: fields.URL, Description: fields.Description, EventTypes: fields.EventTypes, Secret: sealed, CreatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("create endpoint: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := toEndpoint(row)
	out.Secret = secret
	return &out, nil
}

func (w *WebhookEndpoints) List(ctx context.Context, accountID uuid.UUID, env store.Environment) ([]WebhookEndpoint, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := validEnvironment(env); err != nil {
		return nil, err
	}
	if err := w.c.requireAccount(ctx, merchant, accountID, env, identity.ManageWebhooks); err != nil {
		return nil, err
	}
	rows, err := w.c.queries.ListWebhookEndpoints(ctx, store.ListWebhookEndpointsParams{AccountID: accountID, Environment: env})
	if err != nil {
		return nil, fmt.Errorf("list endpoints: %w", err)
	}
	out := make([]WebhookEndpoint, 0, len(rows))
	for _, row := range rows {
		out = append(out, toEndpoint(row))
	}
	return out, nil
}

func (w *WebhookEndpoints) Get(ctx context.Context, id uuid.UUID) (*WebhookEndpoint, error) {
	row, err := w.endpointFor(ctx, id)
	if err != nil {
		return nil, err
	}
	out := toEndpoint(row)
	return &out, nil
}

func (w *WebhookEndpoints) Update(ctx context.Context, r UpdateWebhookEndpointRequest) (*WebhookEndpoint, error) {
	if _, err := w.endpointFor(ctx, r.ID); err != nil {
		return nil, err
	}
	if len(r.Mask) == 0 {
		return nil, invalid(reason.NothingToUpdate)
	}
	var updated store.WebhookEndpoint
	err := w.c.inTx(ctx, func(q *store.Queries) error {
		row, err := q.LockWebhookEndpoint(ctx, r.ID)
		if err != nil {
			return notFound(err, "lock endpoint")
		}
		now, err := q.NowAfterLocking(ctx)
		if err != nil {
			return fmt.Errorf("read database time: %w", err)
		}
		next, err := merged(row, r)
		if err != nil {
			return err
		}
		p := store.UpdateWebhookEndpointParams{ID: row.ID, URL: next.URL, Description: next.Description, EventTypes: next.EventTypes, Enabled: next.Enabled, DisabledAt: row.DisabledAt, FailingSince: row.FailingSince, UpdatedAt: now}
		switch {
		case next.Enabled && !row.Enabled:
			p.DisabledAt, p.FailingSince = nil, nil
		case !next.Enabled && row.Enabled:
			if err := q.FailPendingDeliveries(ctx, row.ID); err != nil {
				return fmt.Errorf("end the endpoint's pending deliveries: %w", err)
			}
		}
		updated, err = q.UpdateWebhookEndpoint(ctx, p)
		if err != nil {
			return fmt.Errorf("update endpoint: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := toEndpoint(updated)
	return &out, nil
}

func merged(row store.WebhookEndpoint, r UpdateWebhookEndpointRequest) (WebhookEndpointFields, error) {
	next := WebhookEndpointFields{URL: row.URL, Description: row.Description, EventTypes: row.EventTypes, Enabled: row.Enabled}
	for _, field := range r.Mask {
		switch field {
		case "url":
			next.URL = r.Fields.URL
		case "description":
			next.Description = r.Fields.Description
		case "event_types":
			next.EventTypes = r.Fields.EventTypes
		case "enabled":
			next.Enabled = r.Fields.Enabled
		default:
			return next, invalid(reason.UpdateMaskInvalid, reason.Params{"path": field})
		}
	}
	return next.clean()
}

func lockKey(accountID uuid.UUID) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("webhook_endpoints:"))
	_, _ = h.Write(accountID[:])
	return int64(h.Sum64())
}

func (w *WebhookEndpoints) Delete(ctx context.Context, id uuid.UUID) error {
	row, err := w.endpointFor(ctx, id)
	if err != nil {
		return err
	}
	if _, err := w.c.queries.DeleteWebhookEndpoint(ctx, row.ID); err != nil {
		return fmt.Errorf("delete endpoint: %w", err)
	}
	return nil
}

func (w *WebhookEndpoints) RevealSecret(ctx context.Context, id uuid.UUID) (string, error) {
	row, err := w.endpointFor(ctx, id)
	if err != nil {
		return "", err
	}
	secret, err := w.secrets.Open(row.ID, row.Secret)
	if err != nil {
		return "", fmt.Errorf("open the webhook secret: %w", err)
	}
	return secret, nil
}

func (w *WebhookEndpoints) Deliveries(ctx context.Context, r ListWebhookDeliveriesRequest) (List[WebhookDelivery], error) {
	row, err := w.endpointFor(ctx, r.EndpointID)
	if err != nil {
		return List[WebhookDelivery]{}, err
	}
	size, err := r.Page.size()
	if err != nil {
		return List[WebhookDelivery]{}, err
	}
	beforeAt, beforeID := r.Page.before()
	rows, err := w.c.queries.ListWebhookDeliveries(ctx, store.ListWebhookDeliveriesParams{EndpointID: row.ID, BeforeCreatedAt: beforeAt, BeforeID: beforeID, PageSize: size + 1})
	if err != nil {
		return List[WebhookDelivery]{}, fmt.Errorf("list deliveries: %w", err)
	}
	out := make([]WebhookDelivery, 0, len(rows))
	for _, d := range rows {
		out = append(out, toDelivery(d.WebhookDelivery, d.Type))
	}
	return listOf(out, size, func(d WebhookDelivery) Cursor { return Cursor{At: d.CreatedAt, ID: d.ID} }), nil
}

func (w *WebhookEndpoints) Resend(ctx context.Context, endpointID, eventID uuid.UUID) (*WebhookDelivery, error) {
	row, err := w.endpointFor(ctx, endpointID)
	if err != nil {
		return nil, err
	}
	var out WebhookDelivery
	err = w.c.inTxWith(ctx, func(tx pgx.Tx, q *store.Queries) error {
		endpoint, err := q.LockWebhookEndpoint(ctx, row.ID)
		if err != nil {
			return notFound(err, "lock endpoint")
		}
		if !endpoint.Enabled {
			return conflict(reason.WebhookEndpointOff)
		}
		d, err := q.LockDeliveryOf(ctx, store.LockDeliveryOfParams{EventID: eventID, EndpointID: endpoint.ID})
		if err != nil {
			return notFound(err, "find the delivery")
		}
		generation := d.Generation + 1
		if err := q.RestartDelivery(ctx, store.RestartDeliveryParams{ID: d.ID, Generation: generation}); err != nil {
			return fmt.Errorf("restart the delivery: %w", err)
		}
		if err := webhooks.Enqueue(ctx, w.c.jobs, tx, webhooks.DeliverArgs{DeliveryID: d.ID, Generation: generation, Attempt: 1}, webhooks.DeliverArgs{}.InsertOpts()); err != nil {
			return err
		}
		withType, err := q.GetWebhookDeliveryWithType(ctx, d.ID)
		if err != nil {
			return fmt.Errorf("read the delivery: %w", err)
		}
		out = toDelivery(withType.WebhookDelivery, withType.Type)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (w *WebhookEndpoints) endpointFor(ctx context.Context, id uuid.UUID) (store.WebhookEndpoint, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return store.WebhookEndpoint{}, err
	}
	return owned(ctx, w.c, merchant, identity.ManageWebhooks, "get endpoint", func(ids []uuid.UUID) (store.WebhookEndpoint, error) {
		return w.c.queries.GetWebhookEndpointInScope(ctx, store.GetWebhookEndpointInScopeParams{ID: id, AccountIDs: ids})
	}, func(r store.WebhookEndpoint) (uuid.UUID, store.Environment) { return r.AccountID, r.Environment })
}

func (f WebhookEndpointFields) clean() (WebhookEndpointFields, error) {
	f.URL = strings.TrimSpace(f.URL)
	if err := publicWebhookURL(f.URL); err != nil {
		return f, err
	}
	var err error
	if f.Description, err = validText("webhook_endpoint.description", f.Description, maxWebhookDescription); err != nil {
		return f, err
	}
	if len(f.EventTypes) == 0 {
		return f, invalid(reason.FieldRequired, reason.Params{"field": "event_types"})
	}
	types := make([]string, 0, len(f.EventTypes))
	for _, t := range f.EventTypes {
		if !slices.Contains(EventTypes, t) {
			return f, invalid(reason.WebhookEventTypeUnknown, reason.Params{"type": t})
		}
		if !slices.Contains(types, t) {
			types = append(types, t)
		}
	}
	slices.Sort(types)
	f.EventTypes = types
	return f, nil
}

func publicWebhookURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > maxWebhookURL || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return invalid(reason.WebhookURLInvalid)
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") || !strings.Contains(host, ".") && net.ParseIP(host) == nil {
		return invalid(reason.WebhookURLNotPublic)
	}
	if addr, err := netip.ParseAddr(host); err == nil && !publichttp.Public(addr) {
		return invalid(reason.WebhookURLNotPublic)
	}
	return nil
}

func toEndpoint(r store.WebhookEndpoint) WebhookEndpoint {
	return WebhookEndpoint{
		ID: r.ID, AccountID: r.AccountID, Environment: r.Environment, URL: r.URL, Description: r.Description,
		EventTypes: r.EventTypes, Enabled: r.Enabled, DisabledAt: r.DisabledAt, FailingSince: r.FailingSince,
		TurnOffAt: turnOffAt(r), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func turnOffAt(r store.WebhookEndpoint) *time.Time {
	if !r.Enabled || r.FailingSince == nil {
		return nil
	}
	at := r.FailingSince.Add(webhooks.DisableAfter)
	return &at
}

func toDelivery(d store.WebhookDelivery, eventType string) WebhookDelivery {
	out := WebhookDelivery{
		ID: d.ID, EventID: d.EventID, EventType: eventType, Status: d.Status, Attempts: d.Attempts,
		ResponseStatus: d.ResponseStatus, LastAttemptAt: d.LastAttemptAt, NextAttemptAt: d.NextAttemptAt, CreatedAt: d.CreatedAt,
	}
	if d.ResponseBody != nil {
		out.ResponseBody = *d.ResponseBody
	}
	if d.Error != nil {
		out.Error = *d.Error
	}
	return out
}
