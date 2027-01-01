package payments

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

func (c *core) intentFor(ctx context.Context, merchant Merchant, id uuid.UUID, need identity.Permission) (store.PaymentIntent, error) {
	return owned(ctx, c, merchant, need, "get intent", func(ids []uuid.UUID) (store.PaymentIntent, error) {
		return c.queries.GetPaymentIntentInScope(ctx, store.GetPaymentIntentInScopeParams{ID: id, AccountIDs: ids})
	}, func(r store.PaymentIntent) (uuid.UUID, store.Environment) { return r.AccountID, r.Environment })
}

func (c *core) customerIntent(ctx context.Context, cl Customer, id uuid.UUID) (store.CheckoutSession, store.PaymentIntent, error) {
	session, _, err := c.customerSession(ctx, cl, cl.SessionID)
	if err != nil {
		return store.CheckoutSession{}, store.PaymentIntent{}, err
	}
	if session.PaymentIntentID != id {
		return store.CheckoutSession{}, store.PaymentIntent{}, ErrNotFound
	}
	intent, err := c.queries.GetPaymentIntent(ctx, id)
	if err != nil {
		return store.CheckoutSession{}, store.PaymentIntent{}, notFound(err, "get intent")
	}
	return session, intent, nil
}

func (c *core) sessionFor(ctx context.Context, merchant Merchant, id uuid.UUID, need identity.Permission) (store.CheckoutSession, error) {
	return owned(ctx, c, merchant, need, "get session", func(ids []uuid.UUID) (store.CheckoutSession, error) {
		return c.queries.GetCheckoutSessionInScope(ctx, store.GetCheckoutSessionInScopeParams{ID: id, AccountIDs: ids})
	}, func(r store.CheckoutSession) (uuid.UUID, store.Environment) { return r.AccountID, r.Environment })
}

func (c *core) customerSession(ctx context.Context, cl Customer, id uuid.UUID) (store.CheckoutSession, identity.Account, error) {
	if cl.SessionID != id {
		return store.CheckoutSession{}, identity.Account{}, ErrNotFound
	}
	row, err := c.queries.GetCheckoutSession(ctx, id)
	if err != nil {
		return store.CheckoutSession{}, identity.Account{}, notFound(err, "get session")
	}
	if err := allowKey(cl.Key, row); err != nil {
		return store.CheckoutSession{}, identity.Account{}, err
	}
	account, err := c.account(ctx, row.AccountID)
	if err != nil {
		return store.CheckoutSession{}, identity.Account{}, err
	}
	if err := c.allowOrigin(cl.Origin); err != nil {
		return store.CheckoutSession{}, identity.Account{}, err
	}
	return row, account, nil
}

func allowKey(key CustomerKey, session store.CheckoutSession) error {
	switch k := key.(type) {
	case OwnPage:
		return nil
	case PublishableKey:
		if k.AccountID != session.AccountID {
			return newError(ErrUnauthenticated, reason.PublishableKeyInvalid)
		}
		if k.Environment != session.Environment {
			return newError(ErrUnauthenticated, reason.PublishableKeyWrongMode)
		}
		return nil
	default:
		return newError(ErrUnauthenticated, reason.PublishableKeyRequired)
	}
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

func (c *core) customerAttempt(ctx context.Context, cl Customer, id uuid.UUID) (store.PaymentAttempt, error) {
	a, err := c.queries.GetPaymentAttempt(ctx, id)
	if err != nil {
		return a, notFound(err, "get attempt")
	}
	if _, _, err := c.customerIntent(ctx, cl, a.PaymentIntentID); err != nil {
		return store.PaymentAttempt{}, err
	}
	return a, nil
}

func (c *core) linkFor(ctx context.Context, merchant Merchant, id uuid.UUID, need identity.Permission) (store.PaymentLink, error) {
	return owned(ctx, c, merchant, need, "get link", func(ids []uuid.UUID) (store.PaymentLink, error) {
		return c.queries.GetPaymentLinkInScope(ctx, store.GetPaymentLinkInScopeParams{ID: id, AccountIDs: ids})
	}, func(r store.PaymentLink) (uuid.UUID, store.Environment) { return r.AccountID, r.Environment })
}

func (c *core) visitorLink(ctx context.Context, id uuid.UUID) (store.PaymentLink, identity.Account, error) {
	row, err := c.queries.GetPaymentLink(ctx, id)
	if err != nil {
		return store.PaymentLink{}, identity.Account{}, notFound(err, "get link")
	}
	account, err := c.account(ctx, row.AccountID)
	if err != nil {
		return store.PaymentLink{}, identity.Account{}, err
	}
	return row, account, nil
}

func (c *core) merchantScope(ctx context.Context, merchant Merchant) (identity.Scope, error) {
	switch m := merchant.(type) {
	case User:
		scope, err := c.accounts.ScopeForUser(ctx, m.UserID)
		if err != nil {
			return identity.Scope{}, fmt.Errorf("read the user's accounts: %w", err)
		}
		return scope, nil
	case APIKey:
		return identity.KeyScope(m.AccountID), nil
	default:
		return identity.Scope{}, nil
	}
}

func (c *core) scope(ctx context.Context, merchant Merchant, env store.Environment) (identity.Scope, error) {
	if !merchant.reaches(env) {
		return identity.Scope{}, nil
	}
	return c.merchantScope(ctx, merchant)
}

func (c *core) requireAccount(ctx context.Context, merchant Merchant, accountID uuid.UUID, env store.Environment, need identity.Permission) error {
	scope, err := c.scope(ctx, merchant, env)
	if err != nil {
		return err
	}
	return allowed(merchant, scope, accountID, need)
}

func allowed(merchant Merchant, scope identity.Scope, accountID uuid.UUID, need identity.Permission) error {
	if !scope.Has(accountID) {
		return ErrNotFound
	}
	if scope.Can(accountID, need) {
		return nil
	}
	if _, ok := merchant.(APIKey); ok {
		return newError(ErrForbidden, reason.DashboardOnly)
	}
	return newError(ErrForbidden, reason.RoleNotAllowed)
}

func owned[T any](ctx context.Context, c *core, merchant Merchant, need identity.Permission, what string, get func(accountIDs []uuid.UUID) (T, error), whereOf func(T) (uuid.UUID, store.Environment)) (T, error) {
	var zero T
	scope, err := c.merchantScope(ctx, merchant)
	if err != nil {
		return zero, err
	}
	row, err := get(scope.AccountIDs(identity.ViewPayments))
	if err != nil {
		return zero, notFound(err, what)
	}
	accountID, env := whereOf(row)
	if !merchant.reaches(env) {
		return zero, ErrNotFound
	}
	if err := allowed(merchant, scope, accountID, need); err != nil {
		return zero, err
	}
	return row, nil
}

func (c *core) account(ctx context.Context, id uuid.UUID) (identity.Account, error) {
	account, err := c.accounts.Get(ctx, id)
	if errors.Is(err, identity.ErrAccountNotFound) {
		return identity.Account{}, ErrNotFound
	}
	if err != nil {
		return identity.Account{}, fmt.Errorf("get account: %w", err)
	}
	return account, nil
}

func (c *core) domainFor(ctx context.Context, merchant Merchant, id uuid.UUID, need identity.Permission) (store.PaymentMethodDomain, error) {
	return owned(ctx, c, merchant, need, "get payment method domain", func(ids []uuid.UUID) (store.PaymentMethodDomain, error) {
		return c.queries.GetPaymentMethodDomainInScope(ctx, store.GetPaymentMethodDomainInScopeParams{ID: id, AccountIDs: ids})
	}, func(r store.PaymentMethodDomain) (uuid.UUID, store.Environment) { return r.AccountID, r.Environment })
}

func (c *core) gatewayFor(ctx context.Context, merchant Merchant, id uuid.UUID, need identity.Permission) (store.Gateway, error) {
	return owned(ctx, c, merchant, need, "get gateway", func(ids []uuid.UUID) (store.Gateway, error) {
		return c.queries.GetGatewayInScope(ctx, store.GetGatewayInScopeParams{ID: id, AccountIDs: ids})
	}, func(r store.Gateway) (uuid.UUID, store.Environment) { return r.AccountID, r.Environment })
}

func (c *core) viewable(ctx context.Context, caller Caller, id uuid.UUID) (store.CheckoutSession, identity.Account, error) {
	switch cl := caller.(type) {
	case Customer:
		return c.customerSession(ctx, cl, id)
	case Merchant:
		row, err := c.sessionFor(ctx, cl, id, identity.ViewPayments)
		if err != nil {
			return store.CheckoutSession{}, identity.Account{}, err
		}
		account, err := c.account(ctx, row.AccountID)
		if err != nil {
			return store.CheckoutSession{}, identity.Account{}, err
		}
		return row, account, nil
	default:
		return store.CheckoutSession{}, identity.Account{}, ErrNotFound
	}
}
