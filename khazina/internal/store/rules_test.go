package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/store"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
	"github.com/fidraq/fidraq/khazina/internal/testutil/seed"
)

// The money rules Postgres enforces on its own (design doc, section 5). Each test breaks one.

const (
	foreignKeyViolation = "23503"
	uniqueViolation     = "23505"
	checkViolation      = "23514"
)

func requireRefused(t *testing.T, err error, code string) {
	t.Helper()
	var pgErr *pgconn.PgError
	require.True(t, errors.As(err, &pgErr), "expected a postgres error, got %v", err)
	require.Equal(t, code, pgErr.Code, pgErr.Message)
}

type world struct {
	ctx     context.Context
	db      testutil.TestDB
	q       *store.Queries
	seed    *seed.Seed
	account store.Account
	gateway store.Gateway
	intent  store.PaymentIntent
}

func newWorld(t *testing.T) world {
	db := testutil.SetupIsolatedDB(t)
	s := seed.New(t, db.Pool)
	account := s.Account()
	return world{
		ctx:     context.Background(),
		db:      db,
		q:       store.New(db.Pool),
		seed:    s,
		account: account,
		gateway: s.Gateway(account.ID, store.EnvironmentSandbox),
		intent:  s.PaymentIntent(account.ID, store.EnvironmentSandbox),
	}
}

func TestSecondCaptureRefused(t *testing.T) {
	w := newWorld(t)
	first := w.seed.Attempt(w.intent, w.gateway.ID)
	w.seed.SetAttemptStatus(first, store.PaymentAttemptStatusCapturing)
	w.seed.SetAttemptStatus(first, store.PaymentAttemptStatusSucceeded)

	second := w.seed.Attempt(w.intent, w.gateway.ID)
	_, err := w.q.UpdatePaymentAttempt(w.ctx, seed.StatusParams(second, store.PaymentAttemptStatusCapturing))
	requireRefused(t, err, uniqueViolation)
}

func TestSecondActiveAttemptRefused(t *testing.T) {
	w := newWorld(t)
	w.seed.Attempt(w.intent, w.gateway.ID)

	_, err := w.q.InsertPaymentAttempt(w.ctx, seed.AttemptParams(w.intent, w.gateway.ID))
	requireRefused(t, err, uniqueViolation)
}

func TestGatewayFromAnotherAccountRefused(t *testing.T) {
	w := newWorld(t)
	other := w.seed.Account()
	otherGateway := w.seed.Gateway(other.ID, store.EnvironmentSandbox)

	_, err := w.q.InsertPaymentAttempt(w.ctx, seed.AttemptParams(w.intent, otherGateway.ID))
	requireRefused(t, err, foreignKeyViolation)
}

func TestProductionGatewayForSandboxIntentRefused(t *testing.T) {
	w := newWorld(t)
	production := w.seed.Gateway(w.account.ID, store.EnvironmentProduction)

	_, err := w.q.InsertPaymentAttempt(w.ctx, seed.AttemptParams(w.intent, production.ID))
	requireRefused(t, err, foreignKeyViolation)
}

func TestRepeatedIdempotencyKeyRefused(t *testing.T) {
	w := newWorld(t)
	first := seed.AttemptParams(w.intent, w.gateway.ID)
	_, err := w.q.InsertPaymentAttempt(w.ctx, first)
	require.NoError(t, err)

	otherIntent := w.seed.PaymentIntent(w.account.ID, store.EnvironmentSandbox)
	second := seed.AttemptParams(otherIntent, w.gateway.ID)
	second.IdempotencyKey = first.IdempotencyKey
	_, err = w.q.InsertPaymentAttempt(w.ctx, second)
	requireRefused(t, err, uniqueViolation)
}

func TestCanceledWithoutReasonRefused(t *testing.T) {
	w := newWorld(t)
	attempt := w.seed.Attempt(w.intent, w.gateway.ID)

	_, err := w.q.UpdatePaymentAttempt(w.ctx, seed.StatusParams(attempt, store.PaymentAttemptStatusCanceled))
	requireRefused(t, err, checkViolation)
}

func TestCapturingWithoutCapturingAtRefused(t *testing.T) {
	w := newWorld(t)
	attempt := w.seed.Attempt(w.intent, w.gateway.ID)

	// UpdatePaymentAttempt always stamps capturing_at, so only a hand-written update can skip it.
	_, err := w.db.Pool.Exec(w.ctx, `UPDATE payment_attempts SET status = 'capturing' WHERE id = $1`, attempt.ID)
	requireRefused(t, err, checkViolation)
}

func TestUnverifiedGatewayActivationRefused(t *testing.T) {
	w := newWorld(t)
	gateway := w.seed.UnverifiedGateway(w.account.ID, store.EnvironmentProduction)

	_, err := w.q.ActivateGateway(w.ctx, gateway.ID)
	requireRefused(t, err, checkViolation)
}

func TestCanceledIntentWithoutReasonRefused(t *testing.T) {
	w := newWorld(t)

	_, err := w.q.UpdatePaymentIntentStatus(w.ctx, store.UpdatePaymentIntentStatusParams{
		ID:     w.intent.ID,
		Status: store.PaymentIntentStatusCanceled,
	})
	requireRefused(t, err, checkViolation)
}

func TestStatusUpdatesStampTheirTime(t *testing.T) {
	w := newWorld(t)

	intent, err := w.q.UpdatePaymentIntentStatus(w.ctx, store.UpdatePaymentIntentStatusParams{
		ID:     w.intent.ID,
		Status: store.PaymentIntentStatusSucceeded,
	})
	require.NoError(t, err)
	require.NotNil(t, intent.SucceededAt)

	session, err := w.q.CreateCheckoutSession(w.ctx, store.CreateCheckoutSessionParams{
		AccountID:       w.account.ID,
		Environment:     w.intent.Environment,
		PaymentIntentID: w.intent.ID,
		ExpiresAt:       time.Now().Add(time.Hour),
	})
	require.NoError(t, err)
	session, err = w.q.UpdateCheckoutSessionStatus(w.ctx, store.UpdateCheckoutSessionStatusParams{
		ID:     session.ID,
		Status: store.CheckoutSessionStatusComplete,
	})
	require.NoError(t, err)
	require.NotNil(t, session.CompletedAt)

	attempt := w.seed.Attempt(w.seed.PaymentIntent(w.account.ID, store.EnvironmentSandbox), w.gateway.ID)
	attempt = w.seed.SetAttemptStatus(attempt, store.PaymentAttemptStatusCapturing)
	require.NotNil(t, attempt.CapturingAt)
}
