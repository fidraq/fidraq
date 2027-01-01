package payments

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
)

func TestAnAttemptMadeLaterIsStampedLaterEvenWhenItsTransactionBeganFirst(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	first := w.started(intent.ID, gatewaytest.ChallengeThenApprove)

	pool := testutil.HoldingPool(t, w.db.Pool)
	slow := *w.core
	slow.db, slow.queries = pool, store.New(pool)

	ctx, held := testutil.HoldAfterBegin(t, w.ctx, w.db.Pool)
	type made struct {
		attempt store.PaymentAttempt
		err     error
	}
	late := make(chan made, 1)
	go func() {
		a, err := slow.takeOver(ctx, first.ID, w.newAttempt(intent.ID))
		late <- made{a, err}
	}()
	held.Begun()

	second, err := w.core.takeOver(w.ctx, first.ID, w.newAttempt(intent.ID))
	require.NoError(t, err)
	w.fake.Will(second.ID, gatewaytest.Decline)
	declined, err := w.core.start(w.ctx, second.ID, gateway.StartInput{Token: "tok"})
	require.NoError(t, err)
	require.Equal(t, failed, declined.Status)
	before := w.intent(intent.ID)

	held.Release()
	third := <-late
	require.NoError(t, third.err)

	require.True(t, third.attempt.CreatedAt.After(declined.UpdatedAt), "the attempt made last is created after the one before it ended: %s, %s", third.attempt.CreatedAt, declined.UpdatedAt)
	require.False(t, third.attempt.UpdatedAt.Before(third.attempt.CreatedAt), "an attempt never changes before it exists")
	require.False(t, w.intent(intent.ID).UpdatedAt.Before(before.UpdatedAt), "the intent's last change never moves back in time")
	list, err := w.q.ListPaymentAttemptsPage(w.ctx, store.ListPaymentAttemptsPageParams{PaymentIntentID: intent.ID, PageSize: 10})
	require.NoError(t, err)
	require.Equal(t, third.attempt.ID, list[0].ID, "newest first lists the attempt made last on top")
}

func slowShop(t *testing.T, s *shop) *core {
	pool := testutil.HoldingPool(t, s.db.Pool)
	slow := *s.links.c
	slow.db, slow.queries = pool, store.New(pool)
	return &slow
}

func TestALinkThatEndedAfterItsOpeningBeganOpensNothing(t *testing.T) {
	s := newShop(t)
	link, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym"})
	require.NoError(t, err)
	slow := slowShop(t, s)

	ctx, held := testutil.HoldAfterBegin(t, WithCaller(s.ctx, Visitor{}), s.db.Pool)
	opened := make(chan error, 1)
	go func() {
		_, err := (&Links{c: slow}).Open(ctx, OpenPaymentLinkRequest{ID: link.ID})
		opened <- err
	}()
	ended := held.Begun()
	_, err = s.q.UpdatePaymentLink(s.ctx, store.UpdatePaymentLinkParams{ID: link.ID, IsActive: true, ExpiresAt: &ended, UpdatedAt: ended})
	require.NoError(t, err)

	held.Release()
	err = <-opened
	require.ErrorIs(t, err, ErrConflict, "the opening began before the link ended, but it reads the clock once it holds the link")
	requireReason(t, err, reason.LinkExpired)
	sessions, err := s.sessions.List(s.asUser(), ListCheckoutSessionsRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, LinkID: &link.ID})
	require.NoError(t, err)
	require.Empty(t, sessions.Items)
}

func TestACheckoutOpenedFromALinkIsStampedWhenItHeldTheLink(t *testing.T) {
	s := newShop(t)
	link, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym"})
	require.NoError(t, err)
	slow := slowShop(t, s)

	ctx, held := testutil.HoldAfterBegin(t, WithCaller(s.ctx, Visitor{}), s.db.Pool)
	type result struct {
		opened *CheckoutSession
		err    error
	}
	done := make(chan result, 1)
	go func() {
		opened, err := (&Links{c: slow}).Open(ctx, OpenPaymentLinkRequest{ID: link.ID})
		done <- result{opened, err}
	}()
	waited := held.Begun()
	held.Release()
	got := <-done
	require.NoError(t, got.err)

	session, err := s.q.GetCheckoutSession(s.ctx, got.opened.ID)
	require.NoError(t, err)
	intent, err := s.q.GetPaymentIntent(s.ctx, session.PaymentIntentID)
	require.NoError(t, err)
	require.True(t, session.CreatedAt.After(waited), "the session is made after the wait, not when its transaction began")
	require.Equal(t, session.CreatedAt, intent.CreatedAt, "the session and its payment are made at one time")
	require.Equal(t, sessionLifetime, session.ExpiresAt.Sub(session.CreatedAt), "a session lasts its lifetime from when it was made")
}

func TestAChangeToALinkIsStampedWhenItHeldTheLink(t *testing.T) {
	s := newShop(t)
	link, err := s.links.Create(s.asUser(), CreatePaymentLinkRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, Money: Money{Amount: "5.000", Currency: "BHD"}, Description: "Gym"})
	require.NoError(t, err)
	slow := slowShop(t, s)

	ctx, held := testutil.HoldAfterBegin(t, s.asUser(), s.db.Pool)
	type result struct {
		link *PaymentLink
		err  error
	}
	done := make(chan result, 1)
	off := false
	go func() {
		changed, err := (&Links{c: slow}).Update(ctx, UpdatePaymentLinkRequest{ID: link.ID, IsActive: &off})
		done <- result{changed, err}
	}()
	waited := held.Begun()
	held.Release()
	got := <-done
	require.NoError(t, got.err)
	require.True(t, got.link.UpdatedAt.After(waited), "the change is stamped after the wait, not when its transaction began")
}

func TestAChangeToAGatewayIsStampedWhenItHeldTheAccountsGateways(t *testing.T) {
	w := newConnectWorld(t)
	gw := w.connect("right")
	pool := testutil.HoldingPool(t, w.db.Pool)
	slow := *w.gateways.c
	slow.db, slow.queries = pool, store.New(pool)
	gateways := &Gateways{c: &slow, adapters: w.gateways.adapters}

	for _, c := range []struct {
		name   string
		change func(ctx context.Context) error
	}{
		{"a new name", func(ctx context.Context) error {
			name := "Main bank"
			_, err := gateways.Update(ctx, UpdateGatewayRequest{ID: gw.ID, Name: &name})
			return err
		}},
		{"a failed check", func(ctx context.Context) error {
			w.refuse("right", true)
			_, err := gateways.RefreshCapabilities(ctx, RefreshCapabilitiesRequest(w.by(gw.ID)))
			if errors.Is(err, ErrInvalid) {
				return nil
			}
			return fmt.Errorf("a refused password must fail the check: %w", err)
		}},
	} {
		ctx, held := testutil.HoldAfterBegin(t, w.ctx, w.db.Pool)
		done := make(chan error, 1)
		go func() { done <- c.change(ctx) }()
		waited := held.Begun()
		held.Release()
		require.NoError(t, <-done, c.name)

		row, err := w.q.GetGateway(w.ctx, gw.ID)
		require.NoError(t, err)
		require.True(t, row.UpdatedAt.After(waited), "%s is stamped after the wait, not when its transaction began", c.name)
	}
	row, err := w.q.GetGateway(w.ctx, gw.ID)
	require.NoError(t, err)
	require.Equal(t, "Main bank", row.Name)
	require.NotNil(t, row.CheckFailedAt)
	require.Equal(t, row.UpdatedAt, *row.CheckFailedAt)
}

func TestARouteIsStampedWhenItsGatewayChangeHeldTheLock(t *testing.T) {
	s := newShop(t)
	pool := testutil.HoldingPool(t, s.db.Pool)

	ctx, held := testutil.HoldAfterBegin(t, s.ctx, s.db.Pool)
	done := make(chan error, 1)
	go func() {
		tx, err := pool.Begin(ctx)
		if err != nil {
			done <- err
			return
		}
		defer func() { _ = tx.Rollback(s.ctx) }()
		q := store.New(tx)
		now, err := lockGateways(ctx, q, s.gateway)
		if err != nil {
			done <- err
			return
		}
		if _, err := followCapabilities(ctx, q, now, s.gateway, gateway.Capabilities{Currencies: []string{"BHD", "SAR"}}); err != nil {
			done <- err
			return
		}
		done <- tx.Commit(ctx)
	}()
	waited := held.Begun()
	held.Release()
	require.NoError(t, <-done)

	routes, err := s.q.ListRoutesOfGateways(s.ctx, []uuid.UUID{s.gateway.ID})
	require.NoError(t, err)
	require.Len(t, routes, 2)
	require.Equal(t, "SAR", routes[1].Currency)
	require.True(t, routes[1].CreatedAt.After(waited), "the new route is stamped after the wait, not when its transaction began")
}
