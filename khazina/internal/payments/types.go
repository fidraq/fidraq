package payments

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/metadata"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/ptr"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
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
	Metadata           metadata.Metadata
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
	ID           uuid.UUID
	AccountID    uuid.UUID
	Environment  store.Environment
	Intent       PaymentIntent
	LinkID       *uuid.UUID
	Status       store.CheckoutSessionStatus
	Customer     CustomerDetails
	UIMode       store.CheckoutUiMode
	URL          string
	ReturnURL    string
	ClientSecret string
	ExpiresAt    time.Time
	CompletedAt  *time.Time
	CanceledAt   *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Fields       CustomerFields
}

type PaymentLink struct {
	ID          uuid.UUID
	AccountID   uuid.UUID
	Environment store.Environment
	Amount      money.MinorAmount
	Currency    money.Currency
	Description string
	Metadata    metadata.Metadata
	IsActive    bool
	URL         string
	ExpiresAt   *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Fields      CustomerFields
}

type LinkPage struct {
	ID           uuid.UUID
	MerchantName string
	Amount       money.MinorAmount
	Currency     money.Currency
	Description  string
	TestMode     bool
	Available    bool
	Methods      []gateway.MethodType
	Form         CustomerForm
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
	GatewayReference     string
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
	UIMode        store.CheckoutUiMode
	ClientSecret  string
	ReturnURL     string
	FrameHosts    []string
	Status        store.CheckoutSessionStatus
	ExpiresAt     time.Time
	IntentID      uuid.UUID
	IntentStatus  store.PaymentIntentStatus
	Amount        money.MinorAmount
	Currency      money.Currency
	Description   string
	MerchantName  string
	Customer      CustomerDetails
	Form          CustomerForm
	Entered       CustomerDetails
	TestMode      bool
	Key           PublishableKey
	Methods       []gateway.MethodType
	CardBrands    []gateway.CardBrand
	ClientOrigins []string
	ClientScripts []string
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

type List[T any] struct {
	Items []T
	Next  *Cursor
}

func listOf[T any](items []T, size int32, cursor func(T) Cursor) List[T] {
	if len(items) <= int(size) {
		return List[T]{Items: items}
	}
	items = items[:size]
	next := cursor(items[len(items)-1])
	return List[T]{Items: items, Next: &next}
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
		return 0, invalid(reason.PageSizeOutOfRange, reason.Params{"max": strconv.Itoa(maxPageSize)})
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
		CancellationReason: ptr.Deref(r.CancellationReason),
		Description:        ptr.Deref(r.Description),
		ExternalID:         ptr.Deref(r.ExternalID),
		Metadata:           r.Metadata,
		SucceededAt:        r.SucceededAt,
		CanceledAt:         r.CanceledAt,
		CreatedAt:          r.CreatedAt,
		UpdatedAt:          r.UpdatedAt,
	}
}

func (c *core) toSession(r store.CheckoutSession, intent store.PaymentIntent) CheckoutSession {
	s := CheckoutSession{
		ID:          r.ID,
		AccountID:   r.AccountID,
		Environment: r.Environment,
		Intent:      toIntent(intent),
		LinkID:      r.PaymentLinkID,
		Status:      r.Status,
		Customer:    CustomerDetails{Name: ptr.Deref(r.CustomerName), Phone: ptr.Deref(r.CustomerPhone), Email: ptr.Deref(r.CustomerEmail)},
		UIMode:      r.UiMode,
		ReturnURL:   ptr.Deref(r.ReturnUrl),
		ExpiresAt:   r.ExpiresAt,
		CompletedAt: r.CompletedAt,
		CanceledAt:  r.CanceledAt,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
		Fields:      fieldsOf(r.NameField, r.EmailField, r.PhoneField),
	}
	s.ClientSecret = c.secrets.For(r.ID)
	if r.UiMode == store.CheckoutUiModeHostedPage {
		s.URL = c.checkoutURL + "/c/" + publicid.Encode(publicid.Session, r.ID)
	}
	return s
}

func (c *core) toLink(r store.PaymentLink) PaymentLink {
	return PaymentLink{
		ID:          r.ID,
		AccountID:   r.AccountID,
		Environment: r.Environment,
		Amount:      r.AmountMinor,
		Currency:    r.Currency,
		Description: r.Description,
		Metadata:    r.Metadata,
		IsActive:    r.IsActive,
		URL:         c.checkoutURL + "/l/" + publicid.Encode(publicid.Link, r.ID),
		ExpiresAt:   r.ExpiresAt,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
		Fields:      fieldsOf(r.NameField, r.EmailField, r.PhoneField),
	}
}

func toAttempt(r store.PaymentAttempt) (*Attempt, error) {
	a := &Attempt{
		ID:                 r.ID,
		IntentID:           r.PaymentIntentID,
		GatewayID:          r.GatewayID,
		Method:             r.PaymentMethodType,
		Status:             r.Status,
		CancellationReason: ptr.Deref(r.CancellationReason),
		Authentication: Authentication{
			Method:         ptr.Deref(r.AuthenticationMethod),
			Status:         ptr.Deref(r.AuthenticationStatus),
			ECI:            ptr.Deref(r.ECI),
			LiabilityShift: r.LiabilityShift,
		},
		FailureCode:      ptr.Deref(r.FailureCode),
		GatewayReference: ptr.Deref(r.GatewayReference),
		Customer:         CustomerDetails{Name: ptr.Deref(r.CustomerName), Phone: ptr.Deref(r.CustomerPhone), Email: ptr.Deref(r.CustomerEmail)},
		ExpiresAt:        r.ExpiresAt,
		CreatedAt:        r.CreatedAt,
		UpdatedAt:        r.UpdatedAt,
	}
	if r.Status == store.PaymentAttemptStatusFailed {
		a.GatewayFailureCode = ptr.Deref(r.GatewayFailureCode)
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
