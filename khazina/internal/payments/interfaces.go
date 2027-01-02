package payments

import (
	"context"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
)

type PaymentIntentService interface {
	Get(ctx context.Context, r GetPaymentIntentRequest) (*PaymentIntent, error)
	List(ctx context.Context, r ListPaymentIntentsRequest) (List[PaymentIntent], error)
	Cancel(ctx context.Context, r CancelPaymentIntentRequest) (*PaymentIntent, error)
	CreateAttempt(ctx context.Context, r CreateAttemptRequest) (*CheckoutAttempt, error)
	GetAttempt(ctx context.Context, r GetAttemptRequest) (*CheckoutAttempt, error)
	ContinueAttempt(ctx context.Context, r ContinueAttemptRequest) (*CheckoutAttempt, error)
	RecordReturn(ctx context.Context, r RecordReturnRequest) error
	CancelAttempt(ctx context.Context, r CancelAttemptRequest) (*CheckoutAttempt, error)
	ListAttempts(ctx context.Context, r ListAttemptsRequest) (List[Attempt], error)
	ListGatewayRequests(ctx context.Context, r ListGatewayRequestsRequest) (List[GatewayRequest], error)
}

type CheckoutSessionService interface {
	Create(ctx context.Context, r CreateCheckoutSessionRequest) (*CheckoutSession, error)
	Authenticate(clientSecret string) (uuid.UUID, bool)
	Get(ctx context.Context, r GetCheckoutSessionRequest) (*CheckoutSession, error)
	View(ctx context.Context, r ViewCheckoutSessionRequest) (*CheckoutView, error)
	PrepareMethod(ctx context.Context, r PrepareMethodRequest) (*gateway.ClientConfig, error)
	Cancel(ctx context.Context, r CancelCheckoutSessionRequest) (*CheckoutSession, error)
	List(ctx context.Context, r ListCheckoutSessionsRequest) (List[CheckoutSession], error)
}

type PaymentLinkService interface {
	Create(ctx context.Context, r CreatePaymentLinkRequest) (*PaymentLink, error)
	Get(ctx context.Context, r GetPaymentLinkRequest) (*PaymentLink, error)
	Show(ctx context.Context, r ShowPaymentLinkRequest) (*LinkPage, error)
	List(ctx context.Context, r ListPaymentLinksRequest) (List[PaymentLink], error)
	Update(ctx context.Context, r UpdatePaymentLinkRequest) (*PaymentLink, error)
	Open(ctx context.Context, r OpenPaymentLinkRequest) (*CheckoutSession, error)
}

type GatewayService interface {
	Create(ctx context.Context, r CreateGatewayRequest) (*Gateway, error)
	Get(ctx context.Context, r GetGatewayRequest) (*Gateway, error)
	List(ctx context.Context, r ListGatewaysRequest) (List[Gateway], error)
	Update(ctx context.Context, r UpdateGatewayRequest) (*Gateway, error)
	Activate(ctx context.Context, r ActivateGatewayRequest) (*Gateway, error)
	Deactivate(ctx context.Context, r DeactivateGatewayRequest) (*Gateway, error)
	Delete(ctx context.Context, r DeleteGatewayRequest) error
	RefreshCapabilities(ctx context.Context, r RefreshCapabilitiesRequest) (*Gateway, error)
	SetNotificationSecret(ctx context.Context, r SetNotificationSecretRequest) (*Gateway, error)
	ClearNotificationSecret(ctx context.Context, r ClearNotificationSecretRequest) (*Gateway, error)
}

type GatewayNotificationService interface {
	Receive(ctx context.Context, r ReceiveNotificationRequest) error
}

var (
	_ PaymentIntentService   = (*Intents)(nil)
	_ CheckoutSessionService = (*Sessions)(nil)
	_ PaymentLinkService     = (*Links)(nil)
	_ GatewayService         = (*Gateways)(nil)
)

type PaymentMethodDomainService interface {
	Create(ctx context.Context, r CreatePaymentMethodDomainRequest) (*PaymentMethodDomain, error)
	Get(ctx context.Context, r GetPaymentMethodDomainRequest) (*PaymentMethodDomain, error)
	List(ctx context.Context, r ListPaymentMethodDomainsRequest) (List[PaymentMethodDomain], error)
	Update(ctx context.Context, r UpdatePaymentMethodDomainRequest) (*PaymentMethodDomain, error)
}

type ActivityService interface {
	Summary(ctx context.Context, r ActivitySummaryRequest) (*ActivitySummary, error)
}

type Accounts interface {
	ScopeForUser(ctx context.Context, userID uuid.UUID) (identity.Scope, error)
	Get(ctx context.Context, id uuid.UUID) (identity.Account, error)
}

type PaymentSettingsService interface {
	Get(ctx context.Context, r GetPaymentSettingsRequest) (*PaymentSettings, error)
	Update(ctx context.Context, r UpdatePaymentSettingsRequest) (*PaymentSettings, error)
}

type EventService interface {
	Get(ctx context.Context, r GetEventRequest) (store.Event, error)
	List(ctx context.Context, r ListEventsRequest) (EventPage, error)
}

type WebhookEndpointService interface {
	Create(ctx context.Context, r CreateWebhookEndpointRequest) (*WebhookEndpoint, error)
	List(ctx context.Context, accountID uuid.UUID, env store.Environment) ([]WebhookEndpoint, error)
	Get(ctx context.Context, id uuid.UUID) (*WebhookEndpoint, error)
	Update(ctx context.Context, r UpdateWebhookEndpointRequest) (*WebhookEndpoint, error)
	Delete(ctx context.Context, id uuid.UUID) error
	RevealSecret(ctx context.Context, id uuid.UUID) (string, error)
	Deliveries(ctx context.Context, r ListWebhookDeliveriesRequest) (List[WebhookDelivery], error)
	Resend(ctx context.Context, endpointID, eventID uuid.UUID) (*WebhookDelivery, error)
}
