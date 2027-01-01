package testutil

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type Held struct {
	t       *testing.T
	pool    *pgxpool.Pool
	begin   sync.Once
	free    sync.Once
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
	held, ok := ctx.Value(heldKey{}).(*Held)
	if !ok || ctx.Value(statementKey{}) != "begin" {
		return
	}
	held.begin.Do(func() {
		close(held.begun)
		<-held.release
	})
}

func HoldingPool(t *testing.T, pool *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = holdAfterBegin{}
	holding, err := pgxpool.NewWithConfig(context.Background(), cfg)
	require.NoError(t, err)
	t.Cleanup(holding.Close)
	return holding
}

func HoldAfterBegin(t *testing.T, ctx context.Context, pool *pgxpool.Pool) (context.Context, *Held) {
	t.Helper()
	held := &Held{t: t, pool: pool, begun: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(held.Release)
	return context.WithValue(ctx, heldKey{}, held), held
}

func (h *Held) Begun() time.Time {
	h.t.Helper()
	select {
	case <-h.begun:
	case <-time.After(30 * time.Second):
		require.FailNow(h.t, "the held transaction never began")
	}
	var after time.Time
	require.NoError(h.t, h.pool.QueryRow(context.Background(), "SELECT clock_timestamp()").Scan(&after))
	return after
}

func (h *Held) Release() {
	h.free.Do(func() { close(h.release) })
}
