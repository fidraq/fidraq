package seed

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	identitystore "github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
)

type Seed struct {
	t        *testing.T
	q        *store.Queries
	identity *identitystore.Queries
}

func New(t *testing.T, db store.DBTX) *Seed {
	return &Seed{t: t, q: store.New(db), identity: identitystore.New(db)}
}

func (s *Seed) Account() identitystore.Account {
	s.t.Helper()
	account, _ := s.AccountWithOwner()
	return account
}

func (s *Seed) AccountWithOwner() (identitystore.Account, identitystore.User) {
	s.t.Helper()
	ctx := context.Background()

	user := s.user(ctx, "Test User")

	organization, err := s.identity.CreateOrganization(ctx, identitystore.CreateOrganizationParams{
		Name:           "Test Organization",
		CreatedBy:      user.ID,
		IdempotencyKey: uuid.New(),
		RequestHash:    []byte{0},
		CreatedAt:      time.Now(),
	})
	require.NoError(s.t, err)

	err = s.identity.AddOrganizationMember(ctx, identitystore.AddOrganizationMemberParams{
		OrganizationID: organization.ID,
		UserID:         user.ID,
		Role:           identitystore.OrganizationRoleOwner,
		CreatedAt:      time.Now(),
	})
	require.NoError(s.t, err)

	account, err := s.identity.CreateAccount(ctx, identitystore.CreateAccountParams{OrganizationID: organization.ID, Name: "Test Account", CreatedAt: time.Now()})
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
		Now:           s.now(),
	})
	require.NoError(s.t, err)

	_, err = s.q.RouteCurrencies(ctx, store.RouteCurrenciesParams{AccountID: accountID, Environment: environment, Currencies: []string{"BHD"}, GatewayID: gateway.ID, Now: s.now()})
	require.NoError(s.t, err)
	gateway, err = s.q.GetGateway(ctx, gateway.ID)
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
		CreatedAt:   s.now(),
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
		CreatedAt:       s.now(),
	})
	require.NoError(s.t, err)
	return session
}

func (s *Seed) AttemptParams(intent store.PaymentIntent, gatewayID uuid.UUID) store.InsertPaymentAttemptParams {
	s.t.Helper()

	now := s.now()
	return store.InsertPaymentAttemptParams{
		ID:                uuid.New(),
		AccountID:         intent.AccountID,
		Environment:       intent.Environment,
		PaymentIntentID:   intent.ID,
		GatewayID:         gatewayID,
		PaymentMethodType: store.PaymentMethodTypeCard,
		PayerIP:           netip.MustParseAddr("212.26.0.1"),
		PayerUserAgent:    "seed",
		IdempotencyKey:    uuid.NewString(),
		RequestHash:       make([]byte, 32),
		ExpiresAt:         now.Add(15 * time.Minute),
		CreatedAt:         now,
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

	attempt, err := s.q.UpdatePaymentAttempt(context.Background(), StatusParams(attempt, status, s.now()))
	require.NoError(s.t, err)
	return attempt
}

func StatusParams(attempt store.PaymentAttempt, status store.PaymentAttemptStatus, at time.Time) store.UpdatePaymentAttemptParams {
	return store.UpdatePaymentAttemptParams{
		UpdatedAt:     at,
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

	now := s.now()
	params := StatusParams(attempt, store.PaymentAttemptStatusCapturing, now)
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

func (s *Seed) Teammate(account identitystore.Account, role identitystore.OrganizationRole) identitystore.User {
	s.t.Helper()
	ctx := context.Background()

	user := s.user(ctx, "Teammate")

	err := s.identity.AddOrganizationMember(ctx, identitystore.AddOrganizationMemberParams{
		OrganizationID: account.OrganizationID,
		UserID:         user.ID,
		Role:           role,
		CreatedAt:      time.Now(),
	})
	require.NoError(s.t, err)
	return user
}

func (s *Seed) user(ctx context.Context, name string) identitystore.User {
	s.t.Helper()
	user, err := s.identity.UpsertUserByEmail(ctx, identitystore.UpsertUserByEmailParams{Email: uuid.NewString() + "@example.com", CreatedAt: time.Now()})
	require.NoError(s.t, err)
	require.NoError(s.t, s.identity.SetUserName(ctx, identitystore.SetUserNameParams{ID: user.ID, Name: name, UpdatedAt: time.Now()}))
	user.Name = name
	return user
}
