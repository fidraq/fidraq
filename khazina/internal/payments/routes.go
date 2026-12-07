package payments

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

func chargeable(caps gateway.Capabilities) []string {
	out := make([]string, 0, len(caps.Currencies))
	for _, code := range caps.Currencies {
		if money.Currency(code).Validate() == nil && !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	slices.Sort(out)
	return out
}

func (c *core) routedGateway(ctx context.Context, accountID uuid.UUID, env store.Environment, currency money.Currency) (store.Gateway, error) {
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

func lockGateways(ctx context.Context, q *store.Queries, g store.Gateway) error {
	if err := q.LockAccountGateways(ctx, store.LockAccountGatewaysParams{AccountID: g.AccountID, Environment: g.Environment}); err != nil {
		return fmt.Errorf("lock gateways: %w", err)
	}
	return nil
}

func touch(ctx context.Context, q *store.Queries, self uuid.UUID, changed []store.GatewayRoute) error {
	ids := []uuid.UUID{self}
	for _, r := range changed {
		if !slices.Contains(ids, r.GatewayID) {
			ids = append(ids, r.GatewayID)
		}
	}
	if err := q.TouchGateways(ctx, ids); err != nil {
		return fmt.Errorf("mark gateways changed: %w", err)
	}
	return nil
}

func routeAll(ctx context.Context, q *store.Queries, g store.Gateway, currencies []string) error {
	before, err := q.ListGatewayRoutes(ctx, store.ListGatewayRoutesParams{AccountID: g.AccountID, Environment: g.Environment})
	if err != nil {
		return fmt.Errorf("list gateway routes: %w", err)
	}
	moved, err := q.RouteCurrencies(ctx, store.RouteCurrenciesParams{AccountID: g.AccountID, Environment: g.Environment, Currencies: currencies, GatewayID: g.ID})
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
	return touch(ctx, q, g.ID, losers)
}

func followCapabilities(ctx context.Context, q *store.Queries, g store.Gateway, caps gateway.Capabilities) error {
	routed, err := q.ListRoutesOfGateways(ctx, []uuid.UUID{g.ID})
	if err != nil {
		return fmt.Errorf("list gateway routes: %w", err)
	}
	if len(routed) == 0 {
		return nil
	}
	currencies := chargeable(caps)
	dropped, err := q.UnrouteCurrenciesOfGateway(ctx, store.UnrouteCurrenciesOfGatewayParams{GatewayID: g.ID, Keep: currencies})
	if err != nil {
		return fmt.Errorf("unroute dropped currencies: %w", err)
	}
	added, err := q.RouteFreeCurrencies(ctx, store.RouteFreeCurrenciesParams{AccountID: g.AccountID, Environment: g.Environment, Currencies: currencies, GatewayID: g.ID})
	if err != nil {
		return fmt.Errorf("route new currencies: %w", err)
	}
	if len(dropped) == 0 && len(added) == 0 {
		return nil
	}
	return touch(ctx, q, g.ID, nil)
}
