// Package seed builds test data through the real store queries, so seeds break when the schema does.
package seed

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/store"
)

type Seed struct {
	t *testing.T
	q *store.Queries
}

func New(t *testing.T, db store.DBTX) *Seed {
	return &Seed{t: t, q: store.New(db)}
}

func (s *Seed) Account() store.Account {
	s.t.Helper()
	ctx := context.Background()

	user, err := s.q.UpsertUserByEmail(ctx, store.UpsertUserByEmailParams{
		Name:  "Test User",
		Email: uuid.NewString() + "@example.com",
	})
	require.NoError(s.t, err)

	organizationID, err := s.q.CreateOrganizationWithOwner(ctx, store.CreateOrganizationWithOwnerParams{
		Name:   "Test Organization",
		UserID: user.ID,
	})
	require.NoError(s.t, err)

	account, err := s.q.CreateAccount(ctx, store.CreateAccountParams{OrganizationID: organizationID, Name: "Test Account"})
	require.NoError(s.t, err)
	return account
}

func (s *Seed) UnverifiedGateway(accountID uuid.UUID, environment store.Environment) store.Gateway {
	s.t.Helper()

	gateway, err := s.q.CreateGateway(context.Background(), store.CreateGatewayParams{
		AccountID:   accountID,
		Environment: environment,
		Type:        store.GatewayTypeMpgs,
		Name:        "Test Gateway",
		Config:      []byte(`{}`),
		Secret:      []byte("secret"),
	})
	require.NoError(s.t, err)
	return gateway
}

func (s *Seed) Gateway(accountID uuid.UUID, environment store.Environment) store.Gateway {
	s.t.Helper()
	ctx := context.Background()

	gateway := s.UnverifiedGateway(accountID, environment)
	_, err := s.q.SetGatewayVerified(ctx, store.SetGatewayVerifiedParams{
		ID:           gateway.ID,
		Secret:       gateway.Secret,
		Capabilities: []byte(`{}`),
	})
	require.NoError(s.t, err)

	gateway, err = s.q.ActivateGateway(ctx, gateway.ID)
	require.NoError(s.t, err)
	return gateway
}

func (s *Seed) PaymentIntent(accountID uuid.UUID, environment store.Environment) store.PaymentIntent {
	s.t.Helper()

	intent, err := s.q.CreatePaymentIntent(context.Background(), store.CreatePaymentIntentParams{
		AccountID:   accountID,
		Environment: environment,
		AmountMinor: 1000,
		Currency:    "BHD",
	})
	require.NoError(s.t, err)
	return intent
}

func AttemptParams(intent store.PaymentIntent, gatewayID uuid.UUID) store.InsertPaymentAttemptParams {
	return store.InsertPaymentAttemptParams{
		AccountID:         intent.AccountID,
		Environment:       intent.Environment,
		PaymentIntentID:   intent.ID,
		GatewayID:         gatewayID,
		PaymentMethodType: store.PaymentMethodTypeCard,
		PayerIP:           netip.MustParseAddr("212.26.0.1"),
		PayerUserAgent:    "seed",
		IdempotencyKey:    uuid.NewString(),
		SessionExpiresAt:  time.Now().Add(time.Hour),
	}
}

func (s *Seed) Attempt(intent store.PaymentIntent, gatewayID uuid.UUID) store.PaymentAttempt {
	s.t.Helper()

	attempt, err := s.q.InsertPaymentAttempt(context.Background(), AttemptParams(intent, gatewayID))
	require.NoError(s.t, err)
	return attempt
}

func (s *Seed) SetAttemptStatus(attempt store.PaymentAttempt, status store.PaymentAttemptStatus) store.PaymentAttempt {
	s.t.Helper()

	attempt, err := s.q.UpdatePaymentAttempt(context.Background(), StatusParams(attempt, status))
	require.NoError(s.t, err)
	return attempt
}

func StatusParams(attempt store.PaymentAttempt, status store.PaymentAttemptStatus) store.UpdatePaymentAttemptParams {
	return store.UpdatePaymentAttemptParams{
		ID:          attempt.ID,
		Status:      status,
		GatewayData: attempt.GatewayData,
	}
}
