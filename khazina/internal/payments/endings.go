package payments

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

func (c *core) cancelAttempt(ctx context.Context, attemptID uuid.UUID) (store.PaymentAttempt, error) {
	var a store.PaymentAttempt
	err := c.inAttempt(ctx, attemptID, func(l *locked, current store.PaymentAttempt) error {
		a = current
		if current.Status == capturing {
			return &ActiveAttemptError{Attempt: current}
		}
		if !isOpen(current.Status) {
			return nil
		}
		var err error
		a, err = l.write(ctx, cancellation(current, store.PaymentAttemptCancellationReasonCustomerCanceled))
		return err
	})
	return a, err
}

func (c *core) cancelIntent(ctx context.Context, intentID uuid.UUID) error {
	return c.inIntent(ctx, intentID, func(l *locked) error {
		if l.session != nil {
			return conflict(reason.IntentInSession, reason.Params{"session_id": publicid.Encode(publicid.Session, l.session.ID)})
		}
		return l.cancelByMerchant(ctx)
	})
}

func (c *core) cancelSession(ctx context.Context, sessionID uuid.UUID) error {
	intentID, err := c.sessionIntent(ctx, sessionID)
	if err != nil {
		return err
	}
	var expired bool
	err = c.inIntent(ctx, intentID, func(l *locked) error {
		switch l.session.Status {
		case store.CheckoutSessionStatusCanceled:
			return nil
		case store.CheckoutSessionStatusOpen:
		default:
			return sessionClosed(l.session.Status)
		}
		if !l.session.ExpiresAt.After(l.now) {
			var err error
			expired, err = l.expireSession(ctx)
			if err != nil || expired {
				return err
			}
		}
		if err := l.cancelByMerchant(ctx); err != nil {
			return err
		}
		return l.writeSession(ctx, store.CheckoutSessionStatusCanceled)
	})
	if err == nil && expired {
		return conflict(reason.SessionExpired)
	}
	return err
}

func (l *locked) cancelByMerchant(ctx context.Context) error {
	switch l.intent.Status {
	case store.PaymentIntentStatusCanceled:
		return nil
	case store.PaymentIntentStatusSucceeded:
		return conflict(reason.IntentPaid)
	}
	if a := l.active(); a != nil && a.Status == capturing {
		return &ActiveAttemptError{Attempt: *a}
	}
	if err := l.endIntent(ctx, store.PaymentIntentCancellationReasonMerchantCanceled); err != nil {
		return err
	}
	return l.endOpenAttempts(ctx, func(a store.PaymentAttempt) attemptChange {
		return cancellation(a, store.PaymentAttemptCancellationReasonMerchantCanceled)
	})
}

func (c *core) expireSession(ctx context.Context, sessionID uuid.UUID) error {
	intentID, err := c.sessionIntent(ctx, sessionID)
	if err != nil {
		return err
	}
	return c.inIntent(ctx, intentID, func(l *locked) error {
		if l.session.Status != store.CheckoutSessionStatusOpen || l.session.ExpiresAt.After(l.now) {
			return nil
		}
		_, err := l.expireSession(ctx)
		return err
	})
}

func (l *locked) expireSession(ctx context.Context) (bool, error) {
	if a := l.active(); a != nil && a.Status == capturing {
		return false, nil
	}
	if !intentIsFinal(l.intent.Status) {
		if err := l.endIntent(ctx, store.PaymentIntentCancellationReasonExpired); err != nil {
			return false, err
		}
	}
	if err := l.endOpenAttempts(ctx, expiry); err != nil {
		return false, err
	}
	return true, l.writeSession(ctx, store.CheckoutSessionStatusExpired)
}

func (c *core) expireAttempt(ctx context.Context, attemptID uuid.UUID) error {
	return c.inAttempt(ctx, attemptID, func(l *locked, current store.PaymentAttempt) error {
		if !isOpen(current.Status) || current.ExpiresAt.After(l.now) {
			return nil
		}
		_, err := l.write(ctx, expiry(current))
		return err
	})
}

func (c *core) failStuck(ctx context.Context, attemptID uuid.UUID) error {
	return c.inAttempt(ctx, attemptID, func(l *locked, current store.PaymentAttempt) error {
		if current.Status != created || l.now.Sub(current.CreatedAt) <= stuckAfter {
			return nil
		}
		_, err := l.write(ctx, processingError(current))
		return err
	})
}

func (l *locked) endOpenAttempts(ctx context.Context, end func(store.PaymentAttempt) attemptChange) error {
	for _, a := range l.attempts {
		if !isOpen(a.Status) {
			continue
		}
		if _, err := l.write(ctx, end(a)); err != nil {
			return err
		}
	}
	return nil
}

func (c *core) sessionIntent(ctx context.Context, sessionID uuid.UUID) (uuid.UUID, error) {
	s, err := c.queries.GetCheckoutSession(ctx, sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("get session: %w", err)
	}
	return s.PaymentIntentID, nil
}
