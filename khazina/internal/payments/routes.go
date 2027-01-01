package payments

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

func chargeable(caps gateway.Capabilities) []string {
	out := make([]string, 0, len(caps.Currencies))
	for _, code := range caps.Currencies {
		if money.Currency(code).Current() && !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	slices.Sort(out)
	return out
}

func (c *core) routedGateway(ctx context.Context, accountID uuid.UUID, env store.Environment, currency money.Currency) (store.Gateway, error) {
	if !currency.Current() {
		return store.Gateway{}, invalid(reason.CurrencyNotAccepted, reason.Params{"currency": string(currency)})
	}
	g, err := c.queries.GetRoutedGateway(ctx, store.GetRoutedGatewayParams{AccountID: accountID, Environment: env, Currency: string(currency)})
	if err == nil {
		return g, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return g, fmt.Errorf("get the gateway for %s: %w", currency, err)
	}
	routes, err := c.queries.CountGatewayRoutes(ctx, store.CountGatewayRoutesParams{AccountID: accountID, Environment: env})
	if err != nil {
		return g, fmt.Errorf("count gateway routes: %w", err)
	}
	if routes == 0 {
		return g, conflict(reason.NoActiveGateway, reason.Params{"environment": string(env)})
	}
	return g, invalid(reason.CurrencyNotAccepted, reason.Params{"currency": string(currency)})
}

func (c *core) cardGateway(ctx context.Context, accountID uuid.UUID, env store.Environment, currency money.Currency) (store.Gateway, bool, error) {
	g, err := c.routedGateway(ctx, accountID, env, currency)
	switch {
	case err == nil:
		return g, true, nil
	case errors.Is(err, ErrConflict), errors.Is(err, ErrInvalid):
		return g, false, nil
	}
	return g, false, err
}

func (c *core) routesOf(ctx context.Context, q *store.Queries, ids ...uuid.UUID) (map[uuid.UUID][]money.Currency, error) {
	rows, err := q.ListRoutesOfGateways(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list gateway routes: %w", err)
	}
	out := make(map[uuid.UUID][]money.Currency, len(ids))
	for _, r := range rows {
		out[r.GatewayID] = append(out[r.GatewayID], money.Currency(r.Currency))
	}
	return out, nil
}

func lockGateways(ctx context.Context, q *store.Queries, g store.Gateway) (time.Time, error) {
	if err := q.LockAccountGateways(ctx, store.LockAccountGatewaysParams{AccountID: g.AccountID, Environment: g.Environment}); err != nil {
		return time.Time{}, fmt.Errorf("lock gateways: %w", err)
	}
	now, err := q.NowAfterLocking(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("read the clock: %w", err)
	}
	return now, nil
}

func touch(ctx context.Context, q *store.Queries, now time.Time, self uuid.UUID, changed []store.GatewayRoute) error {
	ids := []uuid.UUID{self}
	for _, r := range changed {
		if !slices.Contains(ids, r.GatewayID) {
			ids = append(ids, r.GatewayID)
		}
	}
	if err := q.TouchGateways(ctx, store.TouchGatewaysParams{Now: now, Ids: ids}); err != nil {
		return fmt.Errorf("mark gateways changed: %w", err)
	}
	return nil
}

func routeAll(ctx context.Context, q *store.Queries, now time.Time, g store.Gateway, currencies []string) error {
	before, err := q.ListGatewayRoutes(ctx, store.ListGatewayRoutesParams{AccountID: g.AccountID, Environment: g.Environment})
	if err != nil {
		return fmt.Errorf("list gateway routes: %w", err)
	}
	moved, err := q.RouteCurrencies(ctx, store.RouteCurrenciesParams{AccountID: g.AccountID, Environment: g.Environment, Currencies: currencies, GatewayID: g.ID, Now: now})
	if err != nil {
		return fmt.Errorf("route currencies: %w", err)
	}
	if len(moved) == 0 {
		return nil
	}
	losers := make([]store.GatewayRoute, 0, len(moved))
	for _, b := range before {
		if slices.ContainsFunc(moved, func(m store.GatewayRoute) bool { return m.Currency == b.Currency }) {
			losers = append(losers, b)
		}
	}
	return touch(ctx, q, now, g.ID, losers)
}

type lostCurrencies struct {
	gateway store.Gateway
	codes   []string
	kept    bool
}

func (l *lostCurrencies) raise(ctx context.Context) {
	if l == nil || len(l.codes) == 0 {
		return
	}
	message := "a check found the gateway no longer accepts some currencies; payments in them stop until another gateway that takes them is made active"
	if l.kept {
		message = "a check found the gateway accepts no currency at all; its currencies were kept so payments do not stop, check the gateway with the bank"
	}
	alerts.Raise(ctx, alerts.Alert{
		Kind:    alerts.GatewayCurrencyLost,
		Message: message,
		Fields:  map[string]string{"gateway_id": publicid.Encode(publicid.Gateway, l.gateway.ID), "account_id": l.gateway.AccountID.String(), "environment": string(l.gateway.Environment), "currencies": strings.Join(l.codes, ",")},
	})
}

func followCapabilities(ctx context.Context, q *store.Queries, now time.Time, g store.Gateway, caps gateway.Capabilities) (*lostCurrencies, error) {
	routed, err := q.ListRoutesOfGateways(ctx, []uuid.UUID{g.ID})
	if err != nil {
		return nil, fmt.Errorf("list gateway routes: %w", err)
	}
	if len(routed) == 0 {
		return nil, nil
	}
	currencies := chargeable(caps)
	if len(currencies) == 0 {
		lost := &lostCurrencies{gateway: g, kept: true}
		for _, r := range routed {
			lost.codes = append(lost.codes, r.Currency)
		}
		return lost, nil
	}
	dropped, err := q.UnrouteCurrenciesOfGateway(ctx, store.UnrouteCurrenciesOfGatewayParams{GatewayID: g.ID, Keep: currencies})
	if err != nil {
		return nil, fmt.Errorf("unroute dropped currencies: %w", err)
	}
	added, err := q.RouteFreeCurrencies(ctx, store.RouteFreeCurrenciesParams{AccountID: g.AccountID, Environment: g.Environment, Currencies: currencies, GatewayID: g.ID, Now: now})
	if err != nil {
		return nil, fmt.Errorf("route new currencies: %w", err)
	}
	if len(dropped) == 0 && len(added) == 0 {
		return nil, nil
	}
	lost := &lostCurrencies{gateway: g}
	for _, r := range dropped {
		lost.codes = append(lost.codes, r.Currency)
	}
	slices.Sort(lost.codes)
	return lost, touch(ctx, q, now, g.ID, nil)
}
