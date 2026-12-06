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
	account, _ := s.AccountWithOwner()
	return account
}

func (s *Seed) AccountWithOwner() (store.Account, store.User) {
	s.t.Helper()
	ctx := context.Background()

	user, err := s.q.UpsertUserByEmail(ctx, store.UpsertUserByEmailParams{
		Name:  "Test User",
		Email: uuid.NewString() + "@example.com",
	})
	require.NoError(s.t, err)

	organization, err := s.q.CreateOrganization(ctx, "Test Organization")
	require.NoError(s.t, err)

	err = s.q.AddOrganizationMember(ctx, store.AddOrganizationMemberParams{
		OrganizationID: organization.ID,
		UserID:         user.ID,
		Role:           store.OrganizationRoleOwner,
	})
	require.NoError(s.t, err)

	account, err := s.q.CreateAccount(ctx, store.CreateAccountParams{OrganizationID: organization.ID, Name: "Test Account"})
	require.NoError(s.t, err)
	return account, user
}

func (s *Seed) UnverifiedGateway(accountID uuid.UUID, environment store.Environment) store.Gateway {
	s.t.Helper()

	gateway, err := s.q.CreateGateway(context.Background(), store.CreateGatewayParams{
		ID:          uuid.New(),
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
	_, err := s.q.SetGatewayCapabilities(ctx, store.SetGatewayCapabilitiesParams{
		ID:            gateway.ID,
		CheckedSecret: gateway.Secret,
		Capabilities:  []byte(`{"card_brands":["mastercard","visa"],"currencies":["BHD"]}`),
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

func (s *Seed) Session(intent store.PaymentIntent) store.CheckoutSession {
	s.t.Helper()

	session, err := s.q.CreateCheckoutSession(context.Background(), store.CreateCheckoutSessionParams{
		AccountID:       intent.AccountID,
		Environment:     intent.Environment,
		PaymentIntentID: intent.ID,
		ExpiresAt:       s.now().Add(24 * time.Hour),
		UiMode:          store.CheckoutUiModeHostedPage,
	})
	require.NoError(s.t, err)
	return session
}

func (s *Seed) AttemptParams(intent store.PaymentIntent, gatewayID uuid.UUID) store.InsertPaymentAttemptParams {
	s.t.Helper()

	return store.InsertPaymentAttemptParams{
		AccountID:         intent.AccountID,
		Environment:       intent.Environment,
		PaymentIntentID:   intent.ID,
		GatewayID:         gatewayID,
		PaymentMethodType: store.PaymentMethodTypeCard,
		PayerIP:           netip.MustParseAddr("212.26.0.1"),
		PayerUserAgent:    "seed",
		IdempotencyKey:    uuid.NewString(),
		RequestHash:       make([]byte, 32),
		ExpiresAt:         s.now().Add(15 * time.Minute),
	}
}

func (s *Seed) Attempt(intent store.PaymentIntent, gatewayID uuid.UUID) store.PaymentAttempt {
	s.t.Helper()

	attempt, err := s.q.InsertPaymentAttempt(context.Background(), s.AttemptParams(intent, gatewayID))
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
		ID:            attempt.ID,
		Version:       attempt.Version,
		Status:        status,
		GatewayData:   attempt.GatewayData,
		CapturingAt:   attempt.CapturingAt,
		CaptureSentAt: attempt.CaptureSentAt,
	}
}

func (s *Seed) CapturingParams(attempt store.PaymentAttempt) store.UpdatePaymentAttemptParams {
	s.t.Helper()

	params := StatusParams(attempt, store.PaymentAttemptStatusCapturing)
	now := s.now()
	params.CapturingAt = &now
	params.CaptureSentAt = &now
	return params
}

func (s *Seed) now() time.Time {
	s.t.Helper()

	now, err := s.q.Now(context.Background())
	require.NoError(s.t, err)
	return now
}

func (s *Seed) Capturing(attempt store.PaymentAttempt) store.PaymentAttempt {
	s.t.Helper()

	attempt, err := s.q.UpdatePaymentAttempt(context.Background(), s.CapturingParams(attempt))
	require.NoError(s.t, err)
	return attempt
}
