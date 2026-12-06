package payments

import (
	"context"
	"fmt"
	"net/url"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/store"
)

func (c *core) intentFor(ctx context.Context, caller Caller, id uuid.UUID) (store.PaymentIntent, error) {
	var (
		row store.PaymentIntent
		err error
	)
	switch cl := caller.(type) {
	case Customer:
		s, sErr := c.customerSession(ctx, cl)
		if sErr != nil {
			return row, sErr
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
		return c.customerSession(ctx, cl)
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

func (c *core) customerSession(ctx context.Context, cl Customer) (store.CheckoutSession, error) {
	row, err := c.queries.GetCheckoutSessionForCustomer(ctx, cl.SessionID)
	if err != nil {
		return row, notFound(err, "get session")
	}
	if err := c.allowOrigin(cl.Origin); err != nil {
		return store.CheckoutSession{}, err
	}
	return row, nil
}

func (c *core) allowOrigin(origin string) error {
	if origin == "" || origin == originOf(c.checkoutURL) {
		return nil
	}
	return newError(ErrForbidden, reason.OriginNotAllowed)
}

func originOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func (c *core) allowedHosts(ctx context.Context, accountID uuid.UUID, env store.Environment) ([]string, error) {
	hosts, err := c.queries.ListEnabledPaymentMethodDomains(ctx, store.ListEnabledPaymentMethodDomainsParams{AccountID: accountID, Environment: env})
	if err != nil {
		return nil, fmt.Errorf("list payment method domains: %w", err)
	}
	return hosts, nil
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
