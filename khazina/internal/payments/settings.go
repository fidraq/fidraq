package payments

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

type (
	PaymentSettings struct {
		AccountID       uuid.UUID
		Environment     store.Environment
		DefaultCurrency money.Currency
		Currencies      []money.Currency
		UpdatedAt       *time.Time
	}
	GetPaymentSettingsRequest struct {
		AccountID   uuid.UUID
		Environment store.Environment
	}
	UpdatePaymentSettingsRequest struct {
		AccountID       uuid.UUID
		Environment     store.Environment
		DefaultCurrency *money.Currency
	}
)

type Settings struct {
	c *core
}

func (s *Settings) Get(ctx context.Context, r GetPaymentSettingsRequest) (*PaymentSettings, error) {
	if err := s.allowed(ctx, r.AccountID, r.Environment, identity.ViewPayments); err != nil {
		return nil, err
	}
	return s.c.settings(ctx, r.AccountID, r.Environment)
}

func (s *Settings) Update(ctx context.Context, r UpdatePaymentSettingsRequest) (*PaymentSettings, error) {
	if err := s.allowed(ctx, r.AccountID, r.Environment, identity.ManageGateways); err != nil {
		return nil, err
	}
	if r.DefaultCurrency == nil {
		return nil, invalid(reason.NothingToUpdate)
	}
	var stored *string
	if *r.DefaultCurrency != "" {
		if err := r.DefaultCurrency.Validate(); err != nil {
			return nil, invalid(reason.CurrencyUnknown, reason.Params{"currency": string(*r.DefaultCurrency)}).because(err)
		}
		current, err := s.c.settings(ctx, r.AccountID, r.Environment)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(current.Currencies, *r.DefaultCurrency) {
			return nil, invalid(reason.CurrencyNotAccepted, reason.Params{"currency": string(*r.DefaultCurrency)})
		}
		code := string(*r.DefaultCurrency)
		stored = &code
	}
	if _, err := s.c.queries.SetDefaultCurrency(ctx, store.SetDefaultCurrencyParams{AccountID: r.AccountID, Environment: r.Environment, DefaultCurrency: stored}); err != nil {
		return nil, fmt.Errorf("save the default currency: %w", err)
	}
	return s.c.settings(ctx, r.AccountID, r.Environment)
}

func (s *Settings) allowed(ctx context.Context, accountID uuid.UUID, env store.Environment, need identity.Permission) error {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return err
	}
	if err := validEnvironment(env); err != nil {
		return err
	}
	return s.c.requireAccount(ctx, merchant, accountID, env, need)
}

func (c *core) settings(ctx context.Context, accountID uuid.UUID, env store.Environment) (*PaymentSettings, error) {
	routes, err := c.queries.ListGatewayRoutes(ctx, store.ListGatewayRoutesParams{AccountID: accountID, Environment: env})
	if err != nil {
		return nil, fmt.Errorf("list gateway routes: %w", err)
	}
	out := &PaymentSettings{AccountID: accountID, Environment: env, Currencies: make([]money.Currency, 0, len(routes))}
	for _, r := range routes {
		if code := money.Currency(r.Currency); code.Current() {
			out.Currencies = append(out.Currencies, code)
		}
	}
	slices.Sort(out.Currencies)
	row, err := c.queries.GetAccountSettings(ctx, store.GetAccountSettingsParams{AccountID: accountID, Environment: env})
	switch {
	case err == nil:
		out.UpdatedAt = &row.UpdatedAt
		if row.DefaultCurrency != nil && slices.Contains(out.Currencies, money.Currency(*row.DefaultCurrency)) {
			out.DefaultCurrency = money.Currency(*row.DefaultCurrency)
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, fmt.Errorf("get account settings: %w", err)
	}
	if out.DefaultCurrency == "" && len(out.Currencies) == 1 {
		out.DefaultCurrency = out.Currencies[0]
	}
	return out, nil
}
