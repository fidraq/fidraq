package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
)

var (
	ErrTransactionNotFound = errors.New("gateway has no record of this transaction")
	ErrInvalidToken        = errors.New("payment token is unknown, used up or not this merchant's")
)

type Adapter interface {
	Prepare(ctx context.Context, intent Intent, method MethodType) (ClientConfig, error)
	Inspect(ctx context.Context, intent Intent, token string) (PaymentMethodDetails, error)
	Start(ctx context.Context, a Attempt, in StartInput) (Step, error)
	Continue(ctx context.Context, a Attempt) (Step, error)
	Capture(ctx context.Context, a Attempt) (Step, error)
	Status(ctx context.Context, a Attempt) (Step, error)
}

type MethodType string

const (
	MethodCard     MethodType = "card"
	MethodApplePay MethodType = "apple_pay"
)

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
	GatewayData    json.RawMessage
	PayerIP        netip.Addr
	PayerUserAgent string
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

type ClientConfig struct {
	Card *CardConfig
}

type CardConfig struct {
	ScriptURL       string
	ScriptIntegrity string
	Params          map[string]string
}
