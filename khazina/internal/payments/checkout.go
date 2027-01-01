package payments

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/metadata"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	phonepkg "github.com/fidraq/fidraq/khazina/internal/pkg/phone"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

const (
	sessionLifetime    = 24 * time.Hour
	minSessionLifetime = attemptLifetime
	maxSessionLifetime = 30 * 24 * time.Hour
	maxDescription     = 500
	maxExternalID      = 255
	maxMetadataKeys    = 20
	maxMetadataKey     = 40
	maxMetadataValue   = 500
	maxCustomerName    = 100
	maxCustomerEmail   = 320
	maxReturnURL       = 2048
)

type Money struct {
	Amount   string
	Currency string
}

func (m Money) parse() (money.MinorAmount, money.Currency, error) {
	currency := money.Currency(m.Currency)
	if err := currency.Validate(); err != nil {
		return 0, "", invalid(reason.CurrencyUnknown, reason.Params{"currency": m.Currency}).because(err)
	}
	amount, err := money.ParseDecimalString(m.Amount, currency)
	if err != nil {
		return 0, "", amountProblem(err, currency)
	}
	if amount <= 0 {
		return 0, "", invalid(reason.AmountNotPositive)
	}
	return amount, currency, nil
}

func (m Money) exact() (money.MinorAmount, money.Currency, error) {
	amount, currency, err := m.parse()
	if err != nil {
		return 0, "", err
	}
	whole, err := money.HasEveryMinorDigit(m.Amount, currency)
	if err != nil {
		return 0, "", err
	}
	if whole {
		return amount, currency, nil
	}
	expected, err := amount.Format(currency)
	if err != nil {
		return 0, "", err
	}
	return 0, "", invalidField(reason.AmountNeedsMinorDigits, reason.Params{"currency": string(currency), "expected": expected}, "amount")
}

func amountProblem(err error, currency money.Currency) *Error {
	switch {
	case errors.Is(err, money.ErrInvalidPrecision):
		return invalid(reason.AmountTooPrecise, reason.Params{"currency": string(currency)}).because(err)
	case errors.Is(err, money.ErrAmountOutOfRange):
		return invalid(reason.AmountTooLarge).because(err)
	default:
		return invalid(reason.AmountNotDecimal).because(err)
	}
}

func validUIMode(mode store.CheckoutUiMode, returnURL string) (store.CheckoutUiMode, *string, error) {
	if mode == "" {
		mode = store.CheckoutUiModeHostedPage
	}
	switch mode {
	case store.CheckoutUiModeHostedPage:
		if returnURL == "" {
			return mode, nil, nil
		}
		if !validReturnURL(returnURL) {
			return "", nil, invalid(reason.ReturnURLInvalid)
		}
		return mode, &returnURL, nil
	case store.CheckoutUiModeEmbeddedPage, store.CheckoutUiModeElements:
		if returnURL == "" {
			return "", nil, invalid(reason.ReturnURLRequired, reason.Params{"ui_mode": string(mode)})
		}
		if !validReturnURL(returnURL) {
			return "", nil, invalid(reason.ReturnURLInvalid)
		}
		return mode, &returnURL, nil
	default:
		return "", nil, invalid(reason.ValueUnknown, reason.Params{"field": "ui_mode"})
	}
}

func validReturnURL(raw string) bool {
	if len(raw) > maxReturnURL || !plainText(raw, false) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		host := u.Hostname()
		return host == "localhost" || host == "127.0.0.1" || host == "::1"
	default:
		return false
	}
}

func validMetadata(given map[string]string) (metadata.Metadata, error) {
	if len(given) > maxMetadataKeys {
		return nil, invalid(reason.MetadataTooMany)
	}
	clean := metadata.Metadata{}
	for key, value := range given {
		if n := utf8.RuneCountInString(key); n < 1 || n > maxMetadataKey || !plainText(key, false) {
			return nil, invalid(reason.MetadataKeyInvalid)
		}
		if utf8.RuneCountInString(value) > maxMetadataValue || !plainText(value, false) {
			return nil, invalid(reason.MetadataValueInvalid)
		}
		clean[key] = value
	}
	return clean, nil
}

func fingerprint(request any) ([]byte, error) {
	raw, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("fingerprint the request: %w", err)
	}
	sum := sha256.Sum256(raw)
	return sum[:], nil
}

func validText(field, value string, limit int) (string, error) {
	value, err := oneLine(field, value, limit)
	return value, onField(err, field)
}

func oneLine(name, value string, limit int) (string, error) {
	if !plainText(value, false) {
		return "", invalid(reason.TextNotOneLine, reason.Params{"field": name})
	}
	return trimmedWithin(name, value, limit)
}

func validLines(field, value string, limit int) (string, error) {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	if !plainText(value, true) {
		return "", invalidField(reason.TextNotPlain, reason.Params{"field": field}, field)
	}
	value, err := trimmedWithin(field, value, limit)
	return value, onField(err, field)
}

func plainText(value string, lines bool) bool {
	if !utf8.ValidString(value) {
		return false
	}
	return !strings.ContainsFunc(value, func(r rune) bool {
		if lines && r == '\n' {
			return false
		}
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || unicode.In(r, unicode.Zl, unicode.Zp)
	})
}

func trimmedWithin(name, value string, limit int) (string, error) {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > limit {
		return "", invalid(reason.TextTooLong, reason.Params{"field": name, "count": strconv.Itoa(limit)})
	}
	return value, nil
}

func validEnvironment(env store.Environment) error {
	if !env.Valid() {
		return invalid(reason.EnvironmentUnknown, reason.Params{"environment": string(env)})
	}
	return nil
}

func (d CustomerDetails) clean(currency money.Currency) (CustomerDetails, error) {
	var err error
	if d.Name, err = validText("customer_details.name", d.Name, maxCustomerName); err != nil {
		return d, err
	}
	phone, ok := phonepkg.E164(d.Phone, phonepkg.RegionFor(string(currency)))
	if !ok {
		return d, invalidField(reason.PhoneInvalid, nil, "customer_details.phone")
	}
	d.Phone = phone
	if !plainText(d.Email, false) {
		return d, invalidField(reason.EmailInvalid, nil, "customer_details.email")
	}
	d.Email = strings.TrimSpace(d.Email)
	if d.Email != "" {
		addr, parseErr := mail.ParseAddress(d.Email)
		if parseErr != nil || addr.Address != d.Email || len(d.Email) > maxCustomerEmail {
			return d, invalidField(reason.EmailInvalid, nil, "customer_details.email")
		}
	}
	return d, nil
}

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func capabilitiesOf(g store.Gateway) (gateway.Capabilities, error) {
	caps := gateway.Capabilities{CardBrands: []gateway.CardBrand{}, Currencies: []string{}}
	if err := json.Unmarshal(g.Capabilities, &caps); err != nil {
		return caps, fmt.Errorf("read gateway %s capabilities: %w", g.ID, err)
	}
	return caps, nil
}

type newCheckout struct {
	AccountID   uuid.UUID
	Environment store.Environment
	Amount      money.MinorAmount
	Currency    money.Currency
	Description string
	ExternalID  string
	LinkID      *uuid.UUID
	Customer    CustomerDetails
	ExpiresAt   time.Time
	Now         time.Time
	UIMode      store.CheckoutUiMode
	ReturnURL   *string
	Metadata    metadata.Metadata
	Fields      CustomerFields
}

func (c *core) createCheckout(ctx context.Context, q *store.Queries, n newCheckout) (CheckoutSession, error) {
	intent, err := q.CreatePaymentIntent(ctx, store.CreatePaymentIntentParams{
		AccountID:   n.AccountID,
		Environment: n.Environment,
		AmountMinor: n.Amount,
		Currency:    n.Currency,
		Description: orNil(n.Description),
		ExternalID:  orNil(n.ExternalID),
		Metadata:    n.Metadata,
		CreatedAt:   n.Now,
	})
	if err != nil {
		return CheckoutSession{}, fmt.Errorf("create intent: %w", err)
	}
	nameField, emailField, phoneField := n.Fields.columns()
	session, err := q.CreateCheckoutSession(ctx, store.CreateCheckoutSessionParams{
		AccountID:       n.AccountID,
		Environment:     n.Environment,
		PaymentIntentID: intent.ID,
		PaymentLinkID:   n.LinkID,
		CustomerName:    orNil(n.Customer.Name),
		CustomerPhone:   orNil(n.Customer.Phone),
		CustomerEmail:   orNil(n.Customer.Email),
		ExpiresAt:       n.ExpiresAt,
		UiMode:          n.UIMode,
		ReturnUrl:       n.ReturnURL,
		NameField:       nameField,
		EmailField:      emailField,
		PhoneField:      phoneField,
		CreatedAt:       n.Now,
	})
	if err != nil {
		return CheckoutSession{}, fmt.Errorf("create session: %w", err)
	}
	return c.toSession(session, intent), nil
}

func (c *core) now(ctx context.Context) (time.Time, error) {
	now, err := c.queries.Now(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("read the clock: %w", err)
	}
	return now, nil
}
