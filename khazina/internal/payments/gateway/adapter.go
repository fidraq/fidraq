package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
)

var (
	ErrTransactionNotFound = errors.New("gateway has no record of this transaction")
	ErrOutcomeUnclear      = errors.New("gateway cannot say yet how this transaction ended")
	ErrInvalidToken        = errors.New("payment token is unknown, used up or not this merchant's")
	ErrInvalidCredentials  = errors.New("the gateway refused the merchant id or password")
)

type Adapter interface {
	Prepare(ctx context.Context, intent Intent, method MethodType) (ClientConfig, error)
	Inspect(ctx context.Context, intent Intent, token string) (PaymentMethodDetails, error)
	Start(ctx context.Context, a Attempt, in StartInput) (Step, error)
	Continue(ctx context.Context, a Attempt) (Step, error)
	Capture(ctx context.Context, a Attempt) (Step, error)
	Status(ctx context.Context, a Attempt) (Step, error)
	Capabilities(ctx context.Context) (Capabilities, error)
}

type Capabilities struct {
	CardBrands []CardBrand `json:"card_brands"`
	Currencies []string    `json:"currencies"`
}

type MethodType string

const MethodCard MethodType = "card"

type Intent struct {
	ID          uuid.UUID
	AmountMinor money.MinorAmount
	Currency    money.Currency
}

type Attempt struct {
	ID             uuid.UUID
	IntentID       uuid.UUID
	AmountMinor    money.MinorAmount
	Currency       money.Currency
	Reference      string
	GatewayData    json.RawMessage
	PayerIP        netip.Addr
	PayerUserAgent string
	Payer          Payer
}

type Payer struct {
	Name  string
	Email string
	Phone string
}

type StartInput struct {
	Token     string
	Browser   Browser
	ReturnURL string
}

type Browser struct {
	AcceptHeader   string
	Language       string
	ScreenWidth    int
	ScreenHeight   int
	ColorDepth     int
	TimeZoneOffset int
}

type ClientAssets struct {
	Origins []string
	Scripts []string
}

type ClientConfig struct {
	Card CardForm
}

type CardForm interface {
	isCardForm()
}

type MPGSHostedSession struct {
	ScriptURL string
	SessionID string
}

func (MPGSHostedSession) isCardForm() {}

type CredentialField string

const (
	CredentialHost       CredentialField = "host"
	CredentialMerchantID CredentialField = "merchant_id"
	CredentialPassword   CredentialField = "password"
)

type CredentialError struct {
	Field     CredentialField
	MaxLength int
}

func (e *CredentialError) Error() string {
	if e.MaxLength > 0 {
		return fmt.Sprintf("invalid gateway %s (at most %d characters)", e.Field, e.MaxLength)
	}
	return fmt.Sprintf("invalid gateway %s", e.Field)
}
