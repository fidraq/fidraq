package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	identitystore "github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
	"github.com/fidraq/fidraq/khazina/internal/testutil/seed"
)

func requireRefused(t *testing.T, err error, constraint string) {
	t.Helper()
	var pgErr *pgconn.PgError
	require.True(t, errors.As(err, &pgErr), "expected a postgres error, got %v", err)
	require.Equal(t, constraint, pgErr.ConstraintName, pgErr.Message)
}

type world struct {
	ctx     context.Context
	db      testutil.TestDB
	q       *store.Queries
	seed    *seed.Seed
	account identitystore.Account
	gateway store.Gateway
	intent  store.PaymentIntent
	now     time.Time
}

func newWorld(t *testing.T) world {
	db := testutil.SetupIsolatedDB(t)
	s := seed.New(t, db.Pool)
	account := s.Account()
	q := store.New(db.Pool)
	now, err := q.Now(context.Background())
	require.NoError(t, err)
	return world{
		ctx:     context.Background(),
		db:      db,
		q:       q,
		now:     now,
		seed:    s,
		account: account,
		gateway: s.Gateway(account.ID, store.EnvironmentTest),
		intent:  s.PaymentIntent(account.ID, store.EnvironmentTest),
	}
}

func TestSecondCaptureRefused(t *testing.T) {
	w := newWorld(t)
	first := w.seed.Attempt(w.intent, w.gateway.ID)
	first = w.seed.Capturing(first)
	w.seed.SetAttemptStatus(first, store.PaymentAttemptStatusSucceeded)

	second := w.seed.Attempt(w.intent, w.gateway.ID)
	_, err := w.q.UpdatePaymentAttempt(w.ctx, w.seed.CapturingParams(second))
	requireRefused(t, err, "idx_payment_attempts_one_capture_per_intent")
}

func TestSecondActiveAttemptRefused(t *testing.T) {
	w := newWorld(t)
	w.seed.Attempt(w.intent, w.gateway.ID)

	_, err := w.q.InsertPaymentAttempt(w.ctx, w.seed.AttemptParams(w.intent, w.gateway.ID))
	requireRefused(t, err, "idx_payment_attempts_one_active_per_intent")
}

func TestGatewayFromAnotherAccountRefused(t *testing.T) {
	w := newWorld(t)
	other := w.seed.Account()
	otherGateway := w.seed.Gateway(other.ID, store.EnvironmentTest)

	_, err := w.q.InsertPaymentAttempt(w.ctx, w.seed.AttemptParams(w.intent, otherGateway.ID))
	requireRefused(t, err, "payment_attempts_gateway_same_account")
}

func TestLiveGatewayForTestIntentRefused(t *testing.T) {
	w := newWorld(t)
	live := w.seed.Gateway(w.account.ID, store.EnvironmentLive)

	_, err := w.q.InsertPaymentAttempt(w.ctx, w.seed.AttemptParams(w.intent, live.ID))
	requireRefused(t, err, "payment_attempts_gateway_same_account")
}

func TestRepeatedIdempotencyKeyRefused(t *testing.T) {
	w := newWorld(t)
	first := w.seed.AttemptParams(w.intent, w.gateway.ID)
	_, err := w.q.InsertPaymentAttempt(w.ctx, first)
	require.NoError(t, err)

	otherIntent := w.seed.PaymentIntent(w.account.ID, store.EnvironmentTest)
	second := w.seed.AttemptParams(otherIntent, w.gateway.ID)
	second.IdempotencyKey = first.IdempotencyKey
	_, err = w.q.InsertPaymentAttempt(w.ctx, second)
	requireRefused(t, err, "payment_attempts_idempotency_key")
}

func TestCanceledWithoutReasonRefused(t *testing.T) {
	w := newWorld(t)
	attempt := w.seed.Attempt(w.intent, w.gateway.ID)

	_, err := w.q.UpdatePaymentAttempt(w.ctx, seed.StatusParams(attempt, store.PaymentAttemptStatusCanceled, w.now))
	requireRefused(t, err, "payment_attempts_cancellation_reason")
}

func TestCapturingWithoutCapturingAtRefused(t *testing.T) {
	w := newWorld(t)
	attempt := w.seed.Attempt(w.intent, w.gateway.ID)

	_, err := w.q.UpdatePaymentAttempt(w.ctx, seed.StatusParams(attempt, store.PaymentAttemptStatusCapturing, w.now))
	requireRefused(t, err, "payment_attempts_capturing_at")
}

func TestOnlyAVerifiedGatewayInItsOwnEnvironmentTakesARoute(t *testing.T) {
	w := newWorld(t)
	gateway := w.seed.UnverifiedGateway(w.account.ID, store.EnvironmentLive)

	now, err := w.q.Now(w.ctx)
	require.NoError(t, err)
	_, err = w.q.RouteCurrencies(w.ctx, store.RouteCurrenciesParams{AccountID: w.account.ID, Environment: store.EnvironmentLive, Currencies: []string{"BHD"}, GatewayID: gateway.ID, Now: now})
	requireRefused(t, err, "gateway_routes_to_routable_gateway")

	verified := w.seed.Gateway(w.account.ID, store.EnvironmentTest)
	_, err = w.q.RouteCurrencies(w.ctx, store.RouteCurrenciesParams{AccountID: w.account.ID, Environment: store.EnvironmentLive, Currencies: []string{"SAR"}, GatewayID: verified.ID, Now: now})
	requireRefused(t, err, "gateway_routes_to_routable_gateway")
	_, err = w.db.Pool.Exec(w.ctx, "UPDATE gateways SET deleted_at = now() WHERE id = $1", verified.ID)
	requireRefused(t, err, "gateway_routes_to_routable_gateway")
}

func TestCanceledIntentWithoutReasonRefused(t *testing.T) {
	w := newWorld(t)

	_, err := w.q.UpdatePaymentIntentStatus(w.ctx, store.UpdatePaymentIntentStatusParams{
		ID:         w.intent.ID,
		Status:     store.PaymentIntentStatusCanceled,
		CanceledAt: &w.now,
		UpdatedAt:  w.now,
	})
	requireRefused(t, err, "payment_intents_cancellation_reason")
}

func TestSucceededIntentWithoutSucceededAtRefused(t *testing.T) {
	w := newWorld(t)

	_, err := w.q.UpdatePaymentIntentStatus(w.ctx, store.UpdatePaymentIntentStatusParams{
		ID:        w.intent.ID,
		Status:    store.PaymentIntentStatusSucceeded,
		UpdatedAt: w.now,
	})
	requireRefused(t, err, "payment_intents_succeeded_at")
}

func TestCompleteSessionWithoutCompletedAtRefused(t *testing.T) {
	w := newWorld(t)
	session, err := w.q.CreateCheckoutSession(w.ctx, store.CreateCheckoutSessionParams{
		AccountID:       w.account.ID,
		Environment:     w.intent.Environment,
		PaymentIntentID: w.intent.ID,
		ExpiresAt:       w.now.Add(time.Hour),
		UiMode:          store.CheckoutUiModeHostedPage,
		CreatedAt:       w.now,
	})
	require.NoError(t, err)

	_, err = w.q.UpdateCheckoutSessionStatus(w.ctx, store.UpdateCheckoutSessionStatusParams{
		ID:        session.ID,
		Status:    store.CheckoutSessionStatusComplete,
		UpdatedAt: w.now,
	})
	requireRefused(t, err, "checkout_sessions_completed_at")
}

func TestFramedSessionsNeedAReturnURL(t *testing.T) {
	w := newWorld(t)
	returnURL := "https://shop.example/thanks"
	params := func(mode store.CheckoutUiMode, url *string) store.CreateCheckoutSessionParams {
		return store.CreateCheckoutSessionParams{
			AccountID:       w.account.ID,
			Environment:     w.intent.Environment,
			PaymentIntentID: w.intent.ID,
			ExpiresAt:       w.now.Add(time.Hour),
			UiMode:          mode,
			ReturnUrl:       url,
			CreatedAt:       w.now,
		}
	}

	_, err := w.q.CreateCheckoutSession(w.ctx, params(store.CheckoutUiModeElements, nil))
	requireRefused(t, err, "checkout_sessions_return_url")
	_, err = w.q.CreateCheckoutSession(w.ctx, params(store.CheckoutUiModeEmbeddedPage, nil))
	requireRefused(t, err, "checkout_sessions_return_url")
	_, err = w.q.CreateCheckoutSession(w.ctx, params(store.CheckoutUiModeHostedPage, &returnURL))
	require.NoError(t, err, "a hosted page may send the customer back to the shop")
}

func TestAnIdempotencyKeyIsPrintableAndExpiresAfterItIsMade(t *testing.T) {
	w := newWorld(t)
	keep := func(key string, lifetime time.Duration) error {
		return w.q.CreateIdempotencyKey(w.ctx, store.CreateIdempotencyKeyParams{
			AccountID:   w.account.ID,
			Environment: w.intent.Environment,
			Key:         key,
			Operation:   "checkout_session.create",
			RequestHash: make([]byte, 32),
			ResourceID:  uuid.New(),
			CreatedAt:   w.now,
			ExpiresAt:   w.now.Add(lifetime),
		})
	}

	requireRefused(t, keep(" order-1001", time.Hour), "idempotency_keys_printable")
	requireRefused(t, keep("order\n1001", time.Hour), "idempotency_keys_printable")
	requireRefused(t, keep("طلب-1001", time.Hour), "idempotency_keys_printable")
	requireRefused(t, keep("order-1001", 0), "idempotency_keys_expire_after_create")
	require.NoError(t, keep("order 1001", time.Hour))
}

func TestPaymentMethodDomainsAreLowercaseAndLocalhostStaysInTestMode(t *testing.T) {
	w := newWorld(t)
	add := func(env store.Environment, name string) error {
		_, err := w.q.CreatePaymentMethodDomain(w.ctx, store.CreatePaymentMethodDomainParams{AccountID: w.account.ID, Environment: env, DomainName: name, Enabled: true})
		return err
	}

	requireRefused(t, add(store.EnvironmentTest, "Shop.example"), "payment_method_domains_lowercase")
	requireRefused(t, add(store.EnvironmentLive, "localhost"), "payment_method_domains_localhost")
	require.NoError(t, add(store.EnvironmentTest, "localhost"))
}
