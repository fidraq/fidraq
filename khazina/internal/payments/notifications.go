package payments

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

const (
	notificationNoteEvery = time.Minute
	MaxNotificationBody   = 64 << 10
)

type (
	SetNotificationSecretRequest struct {
		ID     uuid.UUID
		Secret string
	}
	ClearNotificationSecretRequest struct {
		ID uuid.UUID
	}
	ReceiveNotificationRequest struct {
		GatewayID uuid.UUID
		Header    func(string) string
		Body      []byte
	}
)

func (g *Gateways) SetNotificationSecret(ctx context.Context, r SetNotificationSecretRequest) (*Gateway, error) {
	row, err := g.owned(ctx, r.ID, identity.ManageGateways)
	if err != nil {
		return nil, err
	}
	valid, err := g.adapters.validNotificationSecret(row.Type, r.Secret)
	if err != nil {
		return nil, err
	}
	if !valid {
		return nil, invalid(reason.NotificationSecretInvalid)
	}
	sealed, err := g.adapters.sealNotificationSecret(row.ID, r.Secret)
	if err != nil {
		return nil, fmt.Errorf("encrypt the notification secret: %w", err)
	}
	now, err := g.c.queries.Now(ctx)
	if err != nil {
		return nil, fmt.Errorf("read database time: %w", err)
	}
	saved, err := g.c.queries.SetGatewayNotificationSecret(ctx, store.SetGatewayNotificationSecretParams{ID: row.ID, NotificationSecret: sealed, NotificationSecretSetAt: &now})
	if err != nil {
		return nil, notFound(err, "save the notification secret")
	}
	return g.view(ctx, saved)
}

func (g *Gateways) ClearNotificationSecret(ctx context.Context, r ClearNotificationSecretRequest) (*Gateway, error) {
	row, err := g.owned(ctx, r.ID, identity.ManageGateways)
	if err != nil {
		return nil, err
	}
	now, err := g.c.queries.Now(ctx)
	if err != nil {
		return nil, fmt.Errorf("read database time: %w", err)
	}
	cleared, err := g.c.queries.ClearGatewayNotificationSecret(ctx, store.ClearGatewayNotificationSecretParams{ID: row.ID, UpdatedAt: now})
	if err != nil {
		return nil, notFound(err, "clear the notification secret")
	}
	return g.view(ctx, cleared)
}

type GatewayNotifications struct {
	c        *core
	adapters *Adapters
}

func (n *GatewayNotifications) Receive(ctx context.Context, r ReceiveNotificationRequest) error {
	g, err := n.c.queries.GetGateway(ctx, r.GatewayID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read the gateway: %w", err)
	}
	if g.DeletedAt != nil {
		return nil
	}
	now, err := n.c.queries.Now(ctx)
	if err != nil {
		return fmt.Errorf("read database time: %w", err)
	}
	notice, err := n.adapters.readNotification(g, r.Header, r.Body)
	if errors.Is(err, gateway.ErrNotificationRefused) {
		named, err := n.namesAttemptOf(ctx, g.ID, notice)
		if err != nil {
			return err
		}
		if named && due(g.NotificationRefusedAt, now) {
			if err := n.c.queries.NoteGatewayNotificationRefused(ctx, store.NoteGatewayNotificationRefusedParams{ID: g.ID, NotificationRefusedAt: &now, NotificationSecretSetAt: g.NotificationSecretSetAt}); err != nil {
				return fmt.Errorf("note the refused notification: %w", err)
			}
		}
		return ErrUnauthenticated
	}
	if err != nil {
		return err
	}
	if due(g.NotificationReceivedAt, now) {
		if err := n.c.queries.NoteGatewayNotificationReceived(ctx, store.NoteGatewayNotificationReceivedParams{ID: g.ID, NotificationReceivedAt: &now, NotificationSecretSetAt: g.NotificationSecretSetAt}); err != nil {
			return fmt.Errorf("note the notification: %w", err)
		}
	}
	if !notice.Ours {
		return nil
	}
	return n.check(ctx, g.ID, notice.AttemptID)
}

func (n *GatewayNotifications) namesAttemptOf(ctx context.Context, gatewayID uuid.UUID, notice gateway.Notification) (bool, error) {
	if !notice.Ours {
		return false, nil
	}
	a, err := n.c.queries.GetPaymentAttempt(ctx, notice.AttemptID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the attempt: %w", err)
	}
	return a.GatewayID == gatewayID, nil
}

func due(last *time.Time, now time.Time) bool {
	return last == nil || now.Sub(*last) >= notificationNoteEvery
}

func (n *GatewayNotifications) check(ctx context.Context, gatewayID, attemptID uuid.UUID) error {
	a, err := n.c.queries.GetPaymentAttempt(ctx, attemptID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the attempt: %w", err)
	}
	if a.GatewayID != gatewayID {
		return nil
	}
	return n.c.queueAll(ctx, []jobArgs{CheckAttemptArgs{AttemptID: a.ID}})
}
