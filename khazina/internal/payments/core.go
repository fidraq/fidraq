package payments

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/store"
)

type GatewayResolver interface {
	Adapter(ctx context.Context, g store.Gateway) (gateway.Adapter, error)
}

type core struct {
	db          *pgxpool.Pool
	queries     *store.Queries
	gateways    GatewayResolver
	checkoutURL string
}

type locked struct {
	q        *store.Queries
	now      time.Time
	intent   store.PaymentIntent
	session  *store.CheckoutSession
	attempts []store.PaymentAttempt
}

func (c *core) inTx(ctx context.Context, fn func(q *store.Queries) error) error {
	tx, err := c.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := fn(c.queries.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func (c *core) inIntent(ctx context.Context, intentID uuid.UUID, fn func(l *locked) error) error {
	tx, err := c.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx)
	q := c.queries.WithTx(tx)

	now, err := q.Now(ctx)
	if err != nil {
		return fmt.Errorf("read database time: %w", err)
	}
	intent, err := q.LockPaymentIntent(ctx, intentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock intent: %w", err)
	}
	l := &locked{q: q, now: now, intent: intent}

	session, err := q.LockCheckoutSessionByPaymentIntent(ctx, intentID)
	switch {
	case err == nil:
		l.session = &session
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("lock session: %w", err)
	}

	l.attempts, err = q.LockPaymentAttempts(ctx, intentID)
	if err != nil {
		return fmt.Errorf("lock attempts: %w", err)
	}

	if err := fn(l); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func (c *core) inAttempt(ctx context.Context, attemptID uuid.UUID, fn func(l *locked, a store.PaymentAttempt) error) error {
	a, err := c.queries.GetPaymentAttempt(ctx, attemptID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("get attempt: %w", err)
	}
	return c.inIntent(ctx, a.PaymentIntentID, func(l *locked) error {
		current, err := l.attempt(attemptID)
		if err != nil {
			return err
		}
		return fn(l, current)
	})
}

func (l *locked) attempt(id uuid.UUID) (store.PaymentAttempt, error) {
	for _, a := range l.attempts {
		if a.ID == id {
			return a, nil
		}
	}
	return store.PaymentAttempt{}, ErrNotFound
}

func (l *locked) active() *store.PaymentAttempt {
	for i := range l.attempts {
		if isActive(l.attempts[i].Status) {
			return &l.attempts[i]
		}
	}
	return nil
}

func (l *locked) write(ctx context.Context, p store.UpdatePaymentAttemptParams) (store.PaymentAttempt, error) {
	from, err := l.attempt(p.ID)
	if err != nil {
		return store.PaymentAttempt{}, err
	}
	sameStatus := p.Status == from.Status
	if sameStatus && !isOpen(from.Status) || !sameStatus && !canMove(from.Status, p.Status) {
		return store.PaymentAttempt{}, fmt.Errorf("%w: attempt %s from %s to %s", errImpossibleMove, from.ID, from.Status, p.Status)
	}

	a, err := l.q.UpdatePaymentAttempt(ctx, p)
	if err != nil {
		return store.PaymentAttempt{}, fmt.Errorf("update attempt: %w", err)
	}
	for i := range l.attempts {
		if l.attempts[i].ID == a.ID {
			l.attempts[i] = a
		}
	}
	return a, l.follow(ctx)
}

func (l *locked) follow(ctx context.Context) error {
	if intentIsFinal(l.intent.Status) {
		return nil
	}
	next := intentFollows(l.attempts)
	if next == l.intent.Status {
		return nil
	}
	p := intentUpdate(l.intent)
	p.Status = next
	if next == store.PaymentIntentStatusSucceeded {
		p.SucceededAt = &l.now
	}
	if err := l.writeIntent(ctx, p); err != nil {
		return err
	}
	if next == store.PaymentIntentStatusSucceeded && l.session != nil {
		return l.writeSession(ctx, store.CheckoutSessionStatusComplete)
	}
	return nil
}

func (l *locked) writeIntent(ctx context.Context, p store.UpdatePaymentIntentStatusParams) error {
	intent, err := l.q.UpdatePaymentIntentStatus(ctx, p)
	if err != nil {
		return fmt.Errorf("update intent: %w", err)
	}
	l.intent = intent
	return nil
}

func (l *locked) writeSession(ctx context.Context, status store.CheckoutSessionStatus) error {
	p := store.UpdateCheckoutSessionStatusParams{
		ID:          l.session.ID,
		Status:      status,
		CompletedAt: l.session.CompletedAt,
		CanceledAt:  l.session.CanceledAt,
	}
	switch status {
	case store.CheckoutSessionStatusComplete:
		p.CompletedAt = &l.now
	case store.CheckoutSessionStatusCanceled:
		p.CanceledAt = &l.now
	}
	session, err := l.q.UpdateCheckoutSessionStatus(ctx, p)
	if err != nil {
		return fmt.Errorf("update session: %w", err)
	}
	l.session = &session
	return nil
}

func attemptLog(ctx context.Context, a store.PaymentAttempt) *zerolog.Logger {
	logger := log.Ctx(ctx).With().
		Str("attempt_id", a.ID.String()).
		Str("intent_id", a.PaymentIntentID.String()).
		Str("account_id", a.AccountID.String()).
		Str("gateway_id", a.GatewayID.String()).
		Logger()
	return &logger
}

func intentUpdate(i store.PaymentIntent) store.UpdatePaymentIntentStatusParams {
	return store.UpdatePaymentIntentStatusParams{
		ID:                 i.ID,
		Status:             i.Status,
		CancellationReason: i.CancellationReason,
		SucceededAt:        i.SucceededAt,
		CanceledAt:         i.CanceledAt,
	}
}

func attemptUpdate(a store.PaymentAttempt) store.UpdatePaymentAttemptParams {
	return store.UpdatePaymentAttemptParams{
		ID:                   a.ID,
		Status:               a.Status,
		CancellationReason:   a.CancellationReason,
		GatewayData:          a.GatewayData,
		NextAction:           a.NextAction,
		PaymentMethodDetails: a.PaymentMethodDetails,
		AuthenticationMethod: a.AuthenticationMethod,
		AuthenticationStatus: a.AuthenticationStatus,
		ECI:                  a.ECI,
		LiabilityShift:       a.LiabilityShift,
		FailureCode:          a.FailureCode,
		GatewayFailureCode:   a.GatewayFailureCode,
		CapturingAt:          a.CapturingAt,
		CaptureSentAt:        a.CaptureSentAt,
	}
}
