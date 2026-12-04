package payments

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
	"github.com/fidraq/fidraq/khazina/internal/store"
)

type PaymentIntent struct {
	ID                 uuid.UUID
	AccountID          uuid.UUID
	Environment        store.Environment
	Amount             money.MinorAmount
	Currency           money.Currency
	Status             store.PaymentIntentStatus
	CancellationReason store.PaymentIntentCancellationReason
	Description        string
	ExternalID         string
	Payer              CustomerDetails
	SucceededAt        *time.Time
	CanceledAt         *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

type CustomerDetails struct {
	Name  string
	Phone string
	Email string
}

type CheckoutSession struct {
	ID          uuid.UUID
	AccountID   uuid.UUID
	Environment store.Environment
	Intent      PaymentIntent
	LinkID      *uuid.UUID
	Status      store.CheckoutSessionStatus
	Customer    CustomerDetails
	ExpiresAt   time.Time
	CompletedAt *time.Time
	CanceledAt  *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type PaymentLink struct {
	ID          uuid.UUID
	AccountID   uuid.UUID
	Environment store.Environment
	Amount      money.MinorAmount
	Currency    money.Currency
	Description string
	IsActive    bool
	ExpiresAt   *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type LinkPage struct {
	ID           uuid.UUID
	MerchantName string
	Amount       money.MinorAmount
	Currency     money.Currency
	Description  string
	Available    bool
}

type Authentication struct {
	Method         store.AuthenticationMethod
	Status         store.AuthenticationStatus
	ECI            string
	LiabilityShift *bool
}

type Attempt struct {
	ID                   uuid.UUID
	IntentID             uuid.UUID
	GatewayID            uuid.UUID
	Method               store.PaymentMethodType
	Status               store.PaymentAttemptStatus
	CancellationReason   store.PaymentAttemptCancellationReason
	NextAction           *gateway.NextAction
	PaymentMethodDetails *gateway.PaymentMethodDetails
	Authentication       Authentication
	FailureCode          string
	GatewayFailureCode   string
	Customer             CustomerDetails
	ExpiresAt            time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

type CheckoutAttempt struct {
	ID                   uuid.UUID
	Status               store.PaymentAttemptStatus
	CancellationReason   store.PaymentAttemptCancellationReason
	NextAction           *gateway.NextAction
	PaymentMethodDetails *gateway.PaymentMethodDetails
	FailureCode          string
	Customer             CustomerDetails
	ExpiresAt            time.Time
}

func (a Attempt) forCheckout() *CheckoutAttempt {
	return &CheckoutAttempt{
		ID:                   a.ID,
		Status:               a.Status,
		CancellationReason:   a.CancellationReason,
		NextAction:           a.NextAction,
		PaymentMethodDetails: a.PaymentMethodDetails,
		FailureCode:          a.FailureCode,
		Customer:             a.Customer,
		ExpiresAt:            a.ExpiresAt,
	}
}

type CheckoutView struct {
	SessionID     uuid.UUID
	Status        store.CheckoutSessionStatus
	ExpiresAt     time.Time
	IntentID      uuid.UUID
	IntentStatus  store.PaymentIntentStatus
	Amount        money.MinorAmount
	Currency      money.Currency
	Description   string
	MerchantName  string
	Customer      CustomerDetails
	Entered       CustomerDetails
	Methods       []gateway.MethodType
	ActiveAttempt *CheckoutAttempt
}

type GatewayRequest struct {
	ID              uuid.UUID
	AttemptID       *uuid.UUID
	Method          string
	URL             string
	RequestHeaders  string
	RequestBody     string
	ResponseHeaders string
	ResponseBody    string
	HTTPStatus      int
	Error           string
	StartedAt       time.Time
	FinishedAt      *time.Time
}

type Page struct {
	Size   int32
	Before *Cursor
}

type Cursor struct {
	At time.Time
	ID uuid.UUID
}

const (
	defaultPageSize = 25
	maxPageSize     = 100
)

func (p Page) size() (int32, error) {
	switch {
	case p.Size == 0:
		return defaultPageSize, nil
	case p.Size < 0 || p.Size > maxPageSize:
		return 0, fmt.Errorf("%w: page size must be 1 to %d", ErrInvalid, maxPageSize)
	}
	return p.Size, nil
}

func (p Page) before() (*time.Time, *uuid.UUID) {
	if p.Before == nil {
		return nil, nil
	}
	return &p.Before.At, &p.Before.ID
}

func toIntent(r store.PaymentIntent) PaymentIntent {
	return PaymentIntent{
		ID:                 r.ID,
		AccountID:          r.AccountID,
		Environment:        r.Environment,
		Amount:             r.AmountMinor,
		Currency:           r.Currency,
		Status:             r.Status,
		CancellationReason: r.CancellationReason.PaymentIntentCancellationReason,
		Description:        ptr.Deref(r.Description),
		ExternalID:         ptr.Deref(r.ExternalID),
		SucceededAt:        r.SucceededAt,
		CanceledAt:         r.CanceledAt,
		CreatedAt:          r.CreatedAt,
		UpdatedAt:          r.UpdatedAt,
	}
}

func toSession(r store.CheckoutSession, intent store.PaymentIntent) CheckoutSession {
	return CheckoutSession{
		ID:          r.ID,
		AccountID:   r.AccountID,
		Environment: r.Environment,
		Intent:      toIntent(intent),
		LinkID:      r.PaymentLinkID,
		Status:      r.Status,
		Customer:    CustomerDetails{Name: ptr.Deref(r.CustomerName), Phone: ptr.Deref(r.CustomerPhone), Email: ptr.Deref(r.CustomerEmail)},
		ExpiresAt:   r.ExpiresAt,
		CompletedAt: r.CompletedAt,
		CanceledAt:  r.CanceledAt,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}

func toLink(r store.PaymentLink) PaymentLink {
	return PaymentLink{
		ID:          r.ID,
		AccountID:   r.AccountID,
		Environment: r.Environment,
		Amount:      r.AmountMinor,
		Currency:    r.Currency,
		Description: r.Description,
		IsActive:    r.IsActive,
		ExpiresAt:   r.ExpiresAt,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}

func toAttempt(r store.PaymentAttempt) (*Attempt, error) {
	a := &Attempt{
		ID:                 r.ID,
		IntentID:           r.PaymentIntentID,
		GatewayID:          r.GatewayID,
		Method:             r.PaymentMethodType,
		Status:             r.Status,
		CancellationReason: r.CancellationReason.PaymentAttemptCancellationReason,
		Authentication: Authentication{
			Method:         r.AuthenticationMethod.AuthenticationMethod,
			Status:         r.AuthenticationStatus.AuthenticationStatus,
			ECI:            ptr.Deref(r.ECI),
			LiabilityShift: r.LiabilityShift,
		},
		FailureCode:        ptr.Deref(r.FailureCode),
		GatewayFailureCode: ptr.Deref(r.GatewayFailureCode),
		Customer:           CustomerDetails{Name: ptr.Deref(r.CustomerName), Phone: ptr.Deref(r.CustomerPhone), Email: ptr.Deref(r.CustomerEmail)},
		ExpiresAt:          r.ExpiresAt,
		CreatedAt:          r.CreatedAt,
		UpdatedAt:          r.UpdatedAt,
	}
	if r.NextAction != nil {
		a.NextAction = &gateway.NextAction{}
		if err := json.Unmarshal(r.NextAction, a.NextAction); err != nil {
			return nil, fmt.Errorf("read attempt %s next action: %w", r.ID, err)
		}
	}
	if r.PaymentMethodDetails != nil {
		a.PaymentMethodDetails = &gateway.PaymentMethodDetails{}
		if err := json.Unmarshal(r.PaymentMethodDetails, a.PaymentMethodDetails); err != nil {
			return nil, fmt.Errorf("read attempt %s payment method details: %w", r.ID, err)
		}
	}
	return a, nil
}

func toGatewayRequest(r store.GatewayRequest) GatewayRequest {
	out := GatewayRequest{
		ID:              r.ID,
		AttemptID:       r.PaymentAttemptID,
		Method:          r.Method,
		URL:             r.URL,
		RequestHeaders:  r.RequestHeaders,
		RequestBody:     ptr.Deref(r.RequestBody),
		ResponseHeaders: ptr.Deref(r.ResponseHeaders),
		ResponseBody:    ptr.Deref(r.ResponseBody),
		Error:           ptr.Deref(r.Error),
		StartedAt:       r.StartedAt,
		FinishedAt:      r.FinishedAt,
	}
	if r.HTTPStatus != nil {
		out.HTTPStatus = int(*r.HTTPStatus)
	}
	return out
}
