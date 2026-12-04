package payments

import (
	"context"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/store"
)

func (c *core) intentFor(ctx context.Context, caller Caller, id uuid.UUID) (store.PaymentIntent, error) {
	var (
		row store.PaymentIntent
		err error
	)
	switch cl := caller.(type) {
	case Customer:
		s, sErr := c.queries.GetCheckoutSessionForCustomer(ctx, cl.SessionID)
		if sErr != nil {
			return row, notFound(sErr, "get session")
		}
		if s.PaymentIntentID != id {
			return row, ErrNotFound
		}
		row, err = c.queries.GetPaymentIntent(ctx, id)
	case User:
		row, err = c.queries.GetPaymentIntentForUser(ctx, store.GetPaymentIntentForUserParams{ID: id, UserID: cl.UserID})
	default:
		return row, ErrNotFound
	}
	if err != nil {
		return row, notFound(err, "get intent")
	}
	return row, nil
}

func (c *core) sessionFor(ctx context.Context, caller Caller, id uuid.UUID) (store.CheckoutSession, error) {
	var (
		row store.CheckoutSession
		err error
	)
	switch cl := caller.(type) {
	case Customer:
		if cl.SessionID != id {
			return row, ErrNotFound
		}
		row, err = c.queries.GetCheckoutSessionForCustomer(ctx, id)
	case User:
		row, err = c.queries.GetCheckoutSessionForUser(ctx, store.GetCheckoutSessionForUserParams{ID: id, UserID: cl.UserID})
	default:
		return row, ErrNotFound
	}
	if err != nil {
		return row, notFound(err, "get session")
	}
	return row, nil
}

func (c *core) attemptFor(ctx context.Context, caller Caller, id uuid.UUID) (store.PaymentAttempt, error) {
	a, err := c.queries.GetPaymentAttempt(ctx, id)
	if err != nil {
		return a, notFound(err, "get attempt")
	}
	if _, err := c.intentFor(ctx, caller, a.PaymentIntentID); err != nil {
		return store.PaymentAttempt{}, err
	}
	return a, nil
}

func (c *core) linkFor(ctx context.Context, caller Caller, id uuid.UUID) (store.PaymentLink, error) {
	var (
		row store.PaymentLink
		err error
	)
	switch cl := caller.(type) {
	case User:
		row, err = c.queries.GetPaymentLinkForUser(ctx, store.GetPaymentLinkForUserParams{ID: id, UserID: cl.UserID})
	case Visitor:
		row, err = c.queries.GetPaymentLinkForVisitor(ctx, id)
	default:
		return row, ErrNotFound
	}
	if err != nil {
		return row, notFound(err, "get link")
	}
	return row, nil
}
