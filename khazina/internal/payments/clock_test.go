package payments

import (
	"context"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
)

type heldAfterBegin struct {
	once    sync.Once
	begun   chan struct{}
	release chan struct{}
}

type heldKey struct{}

type statementKey struct{}

type holdAfterBegin struct{}

func (holdAfterBegin) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, statementKey{}, data.SQL)
}

func (holdAfterBegin) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	held, ok := ctx.Value(heldKey{}).(*heldAfterBegin)
	if !ok || ctx.Value(statementKey{}) != "begin" {
		return
	}
	held.once.Do(func() {
		close(held.begun)
		<-held.release
	})
}

func TestAnAttemptMadeLaterIsStampedLaterEvenWhenItsTransactionBeganFirst(t *testing.T) {
	w := newWorld(t)
	intent, _ := w.checkout()
	first := w.started(intent.ID, gatewaytest.ChallengeThenApprove)

	cfg := w.db.Pool.Config()
	cfg.ConnConfig.Tracer = holdAfterBegin{}
	pool, err := pgxpool.NewWithConfig(w.ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	slow := *w.core
	slow.db, slow.queries = pool, store.New(pool)

	held := &heldAfterBegin{begun: make(chan struct{}), release: make(chan struct{})}
	type made struct {
		attempt store.PaymentAttempt
		err     error
	}
	late := make(chan made, 1)
	go func() {
		a, err := slow.takeOver(context.WithValue(w.ctx, heldKey{}, held), first.ID, w.newAttempt(intent.ID))
		late <- made{a, err}
	}()
	<-held.begun

	second, err := w.core.takeOver(w.ctx, first.ID, w.newAttempt(intent.ID))
	require.NoError(t, err)
	w.fake.Will(second.ID, gatewaytest.Decline)
	declined, err := w.core.start(w.ctx, second.ID, gateway.StartInput{Token: "tok"})
	require.NoError(t, err)
	require.Equal(t, failed, declined.Status)
	before := w.intent(intent.ID)

	close(held.release)
	third := <-late
	require.NoError(t, third.err)

	require.True(t, third.attempt.CreatedAt.After(declined.UpdatedAt), "the attempt made last is created after the one before it ended: %s, %s", third.attempt.CreatedAt, declined.UpdatedAt)
	require.False(t, third.attempt.UpdatedAt.Before(third.attempt.CreatedAt), "an attempt never changes before it exists")
	require.False(t, w.intent(intent.ID).UpdatedAt.Before(before.UpdatedAt), "the intent's last change never moves back in time")
	list, err := w.q.ListPaymentAttemptsPage(w.ctx, store.ListPaymentAttemptsPageParams{PaymentIntentID: intent.ID, PageSize: 10})
	require.NoError(t, err)
	require.Equal(t, third.attempt.ID, list[0].ID, "newest first lists the attempt made last on top")
}
